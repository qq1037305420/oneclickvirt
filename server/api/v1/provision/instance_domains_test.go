package provision

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"oneclickvirt/global"
	"oneclickvirt/model/auth"
	domainModel "oneclickvirt/model/domain"
	"oneclickvirt/model/provider"
)

func TestDirectInstanceDomainsWithoutProvision(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	previousDB, previousConfig := global.APP_DB, global.GetAppConfig()
	global.APP_DB = db
	config := previousConfig
	config.JWT.SigningKey = "test-instance-domain-signing-key"
	global.SetAppConfig(config)
	t.Cleanup(func() { global.APP_DB = previousDB; global.SetAppConfig(previousConfig); _ = pool.Close() })
	if err := db.AutoMigrate(&provider.Provider{}, &domainModel.Domain{}); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`CREATE TABLE instances (id integer, provider_id integer, user_id integer, name text, deleted_at datetime)`,
		`INSERT INTO instances (id,provider_id,user_id,name) VALUES (42,15,17,'sample.domain'),(43,15,17,'other.domain')`,
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, item := range []any{
		&provider.Provider{ID: 15, Name: "node", Type: "docker", OwnerAdminID: 9},
		&domainModel.Domain{ID: 20, ProviderID: 15, InstanceID: 42, UserID: 17, DomainName: "app.example.test"},
		&domainModel.Domain{ID: 21, ProviderID: 15, InstanceID: 43, UserID: 17, DomainName: "other.example.test"},
		&domainModel.Domain{ID: 22, ProviderID: 15, InstanceID: 42, UserID: 99, DomainName: "foreign.example.test"},
	} {
		if err := db.Create(item).Error; err != nil {
			t.Fatal(err)
		}
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	actor := auth.AuthContext{UserID: 9, UserType: "normal_admin"}
	r.Use(func(c *gin.Context) { c.Set("auth_context", &actor) })
	RegisterDirectDomainRoutes(r.Group("/instances"))
	request := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer jwt")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}
	const query = "?providerId=15&domain=sample.domain"
	list := request(http.MethodGet, "/instances/42/domains"+query, "")
	if list.Code != 200 || !strings.Contains(list.Body.String(), "app.example.test") ||
		strings.Contains(list.Body.String(), "other.example.test") || strings.Contains(list.Body.String(), "foreign.example.test") ||
		list.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("list = %d %s", list.Code, list.Body.String())
	}
	challenge := func(path string) string {
		t.Helper()
		resp := request(http.MethodGet, path+"&domainName=app.example.test", "")
		var out struct {
			Data struct{ Name, Value, Type string }
		}
		if err := json.Unmarshal(resp.Body.Bytes(), &out); resp.Code != 200 || err != nil ||
			out.Data.Name != "_oneclickvirt.app.example.test" || out.Data.Type != "TXT" || out.Data.Value == "" {
			t.Fatalf("challenge = %d %s", resp.Code, resp.Body.String())
		}
		return out.Data.Value
	}
	first := "/instances/42/domains/verification" + query
	second := "/instances/43/domains/verification?providerId=15&domain=other.domain"
	proof := challenge(first)
	if proof != challenge(first) || proof == challenge(second) {
		t.Fatal("TXT challenge was unstable or accepted across different instances")
	}
	for _, tc := range []struct {
		method, path, body string
		want               int
	}{
		{http.MethodGet, "/instances/42/domains?providerId=15&domain=SAMPLE.DOMAIN", "", 404},
		{http.MethodGet, "/instances/42/domains?providerId=16&domain=sample.domain", "", 404},
		{http.MethodDelete, "/instances/42/domains/21" + query, "", 409},
		{http.MethodDelete, "/instances/42/domains/22" + query, "", 409},
		{http.MethodPost, "/instances/42/domains" + query, `{"domainName":"app.example.test","internalPort":80,"internalIP":"192.0.2.1"}`, 400},
	} {
		if out := request(tc.method, tc.path, tc.body); out.Code != tc.want {
			t.Fatalf("%s %s = %d %s", tc.method, tc.path, out.Code, out.Body.String())
		}
	}
	actor.UserID = 8
	if out := request(http.MethodGet, "/instances/42/domains"+query, ""); out.Code != 404 {
		t.Fatalf("another admin could list: %d %s", out.Code, out.Body.String())
	}
	actor.UserID, actor.APITokenID, actor.APITokenProviderID = 9, 71, 15
	if out := request(http.MethodGet, "/instances/42/domains"+query, ""); out.Code != 404 {
		t.Fatalf("service token could list: %d %s", out.Code, out.Body.String())
	}
}
