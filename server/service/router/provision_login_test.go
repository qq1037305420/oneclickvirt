package router

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"oneclickvirt/global"
	authModel "oneclickvirt/model/auth"
	"oneclickvirt/model/permission"
	userModel "oneclickvirt/model/user"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestBillingAccountLoginAndPingOverPlainHTTP(t *testing.T) {
	t.Setenv("JWT_SIGNING_KEY", "local-fixture-signing-key")
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "billing-account.db")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	prevDB, prevLog := global.APP_DB, global.APP_LOG
	global.APP_DB, global.APP_LOG = db, zap.NewNop()
	t.Cleanup(func() { global.APP_DB, global.APP_LOG = prevDB, prevLog; conn.Close() })
	if err := db.AutoMigrate(&userModel.User{}, &permission.UserPermission{}, &authModel.ApiToken{}); err != nil {
		t.Fatal(err)
	}
	password := "fixture-password-not-real"
	passwordHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	admin := userModel.User{Username: "billing-http-test", Password: string(passwordHash), Status: 1, UserType: "normal_admin"}
	if err := db.Create(&admin).Error; err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	api := engine.Group("/api")
	InitAuthRouter(api)
	InitProvisionRouter(api)
	server := httptest.NewServer(engine)
	defer server.Close()
	login := func(pass string) (int, string) {
		t.Helper()
		data, _ := json.Marshal(map[string]string{"username": admin.Username, "password": pass, "userType": "admin", "loginType": "username"})
		resp, err := server.Client().Post(server.URL+"/api/v1/auth/login", "application/json", strings.NewReader(string(data)))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var body struct {
			Data struct{ Token string }
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, body.Data.Token
	}
	if _, denied := login("wrong-password"); denied != "" {
		t.Fatal("invalid password returned a session")
	}
	status, session := login(password)
	if status != http.StatusOK || session == "" {
		t.Fatalf("HTTP login did not issue a session: status %d", status)
	}
	check := func(path, header string, want int) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if header != "" {
			req.Header.Set("Authorization", header)
		}
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatalf("request to %s failed", strings.Split(path, "?")[0])
		}
		defer resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("%s: status %d, want %d", strings.Split(path, "?")[0], resp.StatusCode, want)
		}
	}
	check("/api/v1/provisions/ping", "", http.StatusUnauthorized)
	check("/api/v1/provisions/ping", "Bearer "+session, http.StatusOK)
	check("/api/v1/provisions/ping?token="+session, "", http.StatusNotFound)
	check("/api/v1/provisions/not-an-order/access", "Bearer "+session, http.StatusNotFound)
}
