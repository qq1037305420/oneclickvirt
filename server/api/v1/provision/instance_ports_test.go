package provision

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"oneclickvirt/global"
	"oneclickvirt/model/auth"
	"oneclickvirt/model/provider"
)

func TestLegacyInstancePortsHTTP(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	previous := global.APP_DB
	global.APP_DB = db
	t.Cleanup(func() { global.APP_DB = previous; _ = pool.Close() })
	if err := db.AutoMigrate(&provider.Provider{}, &provider.Port{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE instances (id integer, provider_id integer, name text, network_type text, deleted_at datetime)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO instances (id,provider_id,name,network_type) VALUES (42,15,'sample.domain','nat_ipv4')").Error; err != nil {
		t.Fatal(err)
	}
	node := provider.Provider{ID: 15, Name: "node", Type: "docker", OwnerAdminID: 9, NetworkType: "nat_ipv4"}
	automatic := provider.Port{ID: 99, InstanceID: 42, ProviderID: 15, GuestPort: 22, HostPort: 20000, PortType: "range_mapped", IsAutomatic: true}
	other := provider.Port{ID: 100, InstanceID: 43, ProviderID: 15, GuestPort: 80, HostPort: 20001, PortType: "manual"}
	for _, model := range []any{&node, &automatic, &other} {
		if err := db.Create(model).Error; err != nil {
			t.Fatal(err)
		}
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	authContext := auth.AuthContext{UserID: 9, UserType: "normal_admin"}
	r.Use(func(c *gin.Context) { c.Set("auth_context", &authContext) })
	const root = "/api/v1/provisions/instances/42/ports"
	r.GET("/api/v1/provisions/instances/:instanceId/ports", ListInstancePorts)
	r.POST("/api/v1/provisions/instances/:instanceId/ports", CreateInstancePort)
	r.DELETE("/api/v1/provisions/instances/:instanceId/ports/:portId", DeleteInstancePort)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer jwt")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}
	const query = "?providerId=15&domain=sample.domain"
	got := request(http.MethodGet, root+query, "")
	if got.Code != 200 || !strings.Contains(got.Body.String(), `"id":99`) || strings.Contains(got.Body.String(), `"id":100`) ||
		got.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("list=%d %s", got.Code, got.Body.String())
	}
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{http.MethodGet, root, "", 200},
		{http.MethodGet, root + "?providerId=15", "", 400},
		{http.MethodGet, root + "?domain=sample.domain", "", 400},
		{http.MethodGet, "/api/v1/provisions/instances/43/ports", "", 404},
		{http.MethodDelete, root + "/100", "", 404},
		{http.MethodDelete, root + "/99", "", 409},
		{http.MethodPost, root, `{"guestPort":53,"protocol":"tcp","ipv6Enabled":true}`, 409},
		{http.MethodGet, root + "?providerId=15&domain=SAMPLE.DOMAIN", "", 404},
		{http.MethodGet, root + "?providerId=16&domain=sample.domain", "", 404},
		{http.MethodGet, "/api/v1/provisions/instances/43/ports" + query, "", 404},
		{http.MethodDelete, root + "/99" + query, "", 409},
		{http.MethodDelete, root + "/100" + query, "", 404},
		{http.MethodPost, root + query, `{"guestPort":53,"protocol":"udp"}`, 400},
		{http.MethodPost, root + query, `{"guestPort":53,"protocol":"tcp","ipv6Enabled":true}`, 409},
	} {
		got := request(tc.method, tc.path, tc.body)
		if got.Code != tc.status {
			t.Fatalf("%s %s = %d: %s", tc.method, tc.path, got.Code, got.Body.String())
		}
	}
	// A rename and stale product-node configuration do not affect ID-only NAT.
	if err := db.Exec("UPDATE instances SET name = 'renamed.domain' WHERE id = 42").Error; err != nil {
		t.Fatal(err)
	}
	if got := request(http.MethodGet, root, ""); got.Code != 200 || !strings.Contains(got.Body.String(), `"id":99`) || strings.Contains(got.Body.String(), `"id":100`) {
		t.Fatalf("renamed instance ID-only list: %d %s", got.Code, got.Body.String())
	}
	authContext.UserID = 8
	if got := request(http.MethodGet, root, ""); got.Code != 404 {
		t.Fatalf("other owner could list by ID: %d", got.Code)
	}
	if got := request(http.MethodPost, root, `{"guestPort":443,"protocol":"tcp"}`); got.Code != 404 {
		t.Fatalf("other owner could add by ID: %d", got.Code)
	}
	if got := request(http.MethodDelete, root+"/99", ""); got.Code != 404 {
		t.Fatalf("other owner could delete by ID: %d", got.Code)
	}
	if got := request(http.MethodGet, root+query, ""); got.Code != 404 {
		t.Fatalf("other owner could list: %d %s", got.Code, got.Body.String())
	}
	authContext.UserID = 9
	authContext.APITokenID = 71
	authContext.APITokenProviderID = 15
	if got := request(http.MethodGet, root+query, ""); got.Code != 404 {
		t.Fatalf("service token could list: %d %s", got.Code, got.Body.String())
	}
	if got := request(http.MethodGet, root, ""); got.Code != 404 {
		t.Fatalf("service token could list by ID: %d", got.Code)
	}
	if got := request(http.MethodPost, root, `{"guestPort":443,"protocol":"tcp"}`); got.Code != 404 {
		t.Fatalf("service token could add by ID: %d", got.Code)
	}
}
