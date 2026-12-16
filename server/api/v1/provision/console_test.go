package provision

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"oneclickvirt/global"
	providerModel "oneclickvirt/model/provider"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestExternalConsoleAllowsOnlyGuestTerminalProtocols(t *testing.T) {
	if !allowedTerminal("serial") || !allowedTerminal("exec") || allowedTerminal("namespace") || allowedTerminal("spice") {
		t.Fatal("external terminal must use guest consoles without exposing namespace entry")
	}
}

func TestConsoleTicketExpiresAndIsNotAnAdminJWT(t *testing.T) {
	t.Setenv("JWT_SIGNING_KEY", "a-test-only-separate-console-secret")
	now := time.Now().Truncate(time.Second)
	token, err := signConsoleTicket(consoleKey(), 42, 7, now.Add(ticketLifetime))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id  uint
		key []byte
		at  time.Time
		ok  bool
	}{
		{42, consoleKey(), now, true}, {43, consoleKey(), now, false},
		{42, consoleKey(), now.Add(ticketLifetime), false},
		{42, []byte("a-test-only-separate-console-secret"), now, false},
	} {
		if _, ok := parseConsoleTicket(token, tc.key, tc.id, tc.at); ok != tc.ok {
			t.Fatalf("ticket accepted=%t: %#v", ok, tc)
		}
	}
}

func TestProvisionConsoleWebSocketPassesRFB(t *testing.T) {
	t.Setenv("JWT_SIGNING_KEY", "test-only-vnc-console-signing-key")
	upstream, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	go func() {
		for {
			conn, err := upstream.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
				_, _ = conn.Write([]byte("RFB 003.008\n"))
				buf := make([]byte, 32)
				_, _ = conn.Read(buf)
			}()
		}
	}()
	db, err := gorm.Open(sqlite.Open("file:vnc-provision?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	defer sqlDB.Close()
	sqlDB.SetMaxOpenConns(1)
	oldDB, oldLog := global.APP_DB, global.APP_LOG
	global.APP_DB, global.APP_LOG = db, zap.NewNop()
	defer func() { global.APP_DB, global.APP_LOG = oldDB, oldLog }()
	if err := db.AutoMigrate(&providerModel.Provider{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE instances (
 id integer primary key, name text, provider_id integer, status text, provider_vm_id text, discovered_data text,
 user_id integer, is_frozen boolean, expires_at datetime, private_ip text, public_ip text, ipv6_address text,
 public_ipv6 text, ssh_host text, ssh_port integer, traffic_limited boolean, traffic_limit_reason text, deleted_at datetime
 )`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE users (id integer primary key, traffic_limited boolean)").Error; err != nil {
		t.Fatal(err)
	}
	node := providerModel.Provider{Name: "vnc fixture", Type: "fixture", Endpoint: "127.0.0.1", ConnectionType: "local"}
	if err := db.Create(&node).Error; err != nil {
		t.Fatal(err)
	}
	metadata := fmt.Sprintf(`{"console":{"protocol":"vnc","port":%d,"host":"127.0.0.1","transport":"local"}}`, upstream.Addr().(*net.TCPAddr).Port)
	if err := db.Exec("INSERT INTO instances (id,name,provider_id,status,discovered_data,user_id,is_frozen,traffic_limited,traffic_limit_reason) VALUES (42,'fixture',?,'running',?,0,false,false,'')", node.ID, metadata).Error; err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	basePath := "/api/v1/public/provision-console/:instanceId"
	router.POST(basePath+"/session", ExchangeConsoleTicket)
	router.GET(basePath, ConsoleInfo)
	router.GET(basePath+"/ws", ConsoleVNC)
	panel := httptest.NewServer(router)
	defer panel.Close()
	token, err := signConsoleTicket(consoleKey(), 42, node.ID, time.Now().Add(ticketLifetime))
	if err != nil {
		t.Fatal(err)
	}
	path := provisionConsolePath(42)
	socketURL := "ws" + strings.TrimPrefix(panel.URL, "http") + path + "/ws?protocol=vnc"
	if ws, re, err := websocket.DefaultDialer.Dial(socketURL, nil); err == nil || re == nil || re.StatusCode != http.StatusUnauthorized {
		if ws != nil {
			ws.Close()
		}
		t.Fatalf("unauthenticated console: %v %v", re, err)
	}
	rq, _ := http.NewRequest(http.MethodPost, panel.URL+path+"/session", strings.NewReader(fmt.Sprintf(`{"ticket":%q}`, token)))
	rq.Header.Set("Content-Type", "application/json")
	rq.Header.Set("Origin", panel.URL)
	rq.Header.Set("Sec-Fetch-Site", "same-origin")
	response, err := panel.Client().Do(rq)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	cookies := response.Cookies()
	if response.StatusCode != 204 || len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].Path != path || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("bad cookie exchange: %d %v", response.StatusCode, cookies)
	}
	header := http.Header{"Cookie": {cookies[0].Name + "=" + cookies[0].Value}, "Origin": {panel.URL}}
	other := header.Clone()
	other.Set("Origin", "https://unrelated.example.test")
	if ws, re, err := websocket.DefaultDialer.Dial(socketURL, other); err == nil || re == nil || re.StatusCode != http.StatusForbidden {
		if ws != nil {
			ws.Close()
		}
		t.Fatalf("cross-origin console must fail: %v %v", re, err)
	}
	infoReq, _ := http.NewRequest(http.MethodGet, panel.URL+path, nil)
	infoReq.Header = header
	infoResponse, err := panel.Client().Do(infoReq)
	if err != nil {
		t.Fatal(err)
	}
	infoBody, _ := io.ReadAll(infoResponse.Body)
	infoResponse.Body.Close()
	if infoResponse.StatusCode != 200 || !strings.Contains(string(infoBody), `"protocol":"vnc"`) {
		t.Fatalf("invalid console capabilities %d: %s", infoResponse.StatusCode, infoBody)
	}
	ws, response, err := websocket.DefaultDialer.Dial(socketURL, header)
	if err != nil {
		t.Fatalf("websocket upgrade: %v %v", response, err)
	}
	defer ws.Close()
	_ = ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	kind, hello, err := ws.ReadMessage()
	if err != nil || kind != websocket.BinaryMessage || string(hello) != "RFB 003.008\n" {
		t.Fatalf("unexpected VNC banner %q (type=%d): %v", hello, kind, err)
	}
}
