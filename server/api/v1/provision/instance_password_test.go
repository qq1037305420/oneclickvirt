package provision

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"oneclickvirt/global"
	"oneclickvirt/model/auth"
)

func TestDirectInstanceAccessHTTP(t *testing.T) {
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
	for _, stmt := range []string{
		"CREATE TABLE providers (id integer, owner_admin_id integer, deleted_at datetime)",
		"CREATE TABLE instances (id integer, provider_id integer, name text, status text, password text, deleted_at datetime)",
		"INSERT INTO providers (id,owner_admin_id) VALUES (15,9)",
		"INSERT INTO instances (id,provider_id,name,status,password) VALUES (42,15,'legacy','running','SyntheticGuest!7')",
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	identity := auth.AuthContext{UserID: 9, UserType: "normal_admin"}
	r.Use(func(c *gin.Context) { c.Set("auth_context", &identity) })
	RegisterDirectPasswordRoutes(r.Group("/api/v1/provisions/instances"))
	req := func(method, path, body string) *httptest.ResponseRecorder {
		q := httptest.NewRequest(method, "/api/v1/provisions/instances/42"+path, strings.NewReader(body))
		q.Header.Set("Authorization", "Bearer fixture")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, q)
		return w
	}
	const query = "?providerId=15&domain=legacy"
	if w := req("GET", "/access"+query, ""); w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" ||
		!strings.Contains(w.Body.String(), `"data":{"password":"SyntheticGuest!7"}`) {
		t.Fatalf("unexpected guest access status/shape: %d", w.Code)
	}
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"GET", "/access?providerId=15&domain=wrong", "", 404},
		{"GET", "/access?providerId=16&domain=legacy", "", 404},
		{"POST", "/password-reset" + query, `{"password":"bad"}`, 400},
		{"GET", "/password-reset/not-an-id" + query, "", 404},
	} {
		if w := req(tc.method, tc.path, tc.body); w.Code != tc.status || strings.Contains(w.Body.String(), "SyntheticGuest!7") {
			t.Fatalf("unexpected status %d at %s", w.Code, tc.path)
		}
	}
	identity.UserID = 10
	if w := req("GET", "/access"+query, ""); w.Code != 404 {
		t.Fatalf("wrong owner got %d", w.Code)
	}
	identity.UserID = 9
	identity.APITokenID = 1
	identity.APITokenProviderID = 15
	if w := req("GET", "/access"+query, ""); w.Code != 404 {
		t.Fatalf("service token got %d", w.Code)
	}
}
