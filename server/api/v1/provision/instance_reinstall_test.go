package provision

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"oneclickvirt/global"
	"oneclickvirt/model/admin"
	"oneclickvirt/model/auth"
	"oneclickvirt/model/provider"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestDirectInstanceReinstallStatusScopesToOriginalActorAndID(t *testing.T) {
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
	if err := db.AutoMigrate(&provider.Provider{}, &admin.Task{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE instances (id INTEGER PRIMARY KEY, provider_id INTEGER, name TEXT, deleted_at DATETIME)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO instances (id,provider_id,name) VALUES (43,15,'sample.domain')").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&provider.Provider{ID: 15, Name: "node", OwnerAdminID: 9}).Error; err != nil {
		t.Fatal(err)
	}
	node, currentID := uint(15), uint(43)
	job := admin.Task{ID: 1, TaskType: "reset", Status: "completed", ProviderID: &node, InstanceID: &currentID,
		TaskData: `{"directReinstallActorId":9,"directReinstallInstanceId":42,"directReinstallDomain":"sample.domain","instanceId":43}`}
	if err := db.Create(&job).Error; err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	authContext := auth.AuthContext{UserID: 9, UserType: "normal_admin"}
	router.Use(func(c *gin.Context) { c.Set("auth_context", &authContext) })
	RegisterDirectReinstallRoutes(router.Group("/api/v1/provisions/instances"))
	request := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1/provisions/instances/"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer jwt")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	const query = "?providerId=15&domain=sample.domain"
	if got := request(http.MethodGet, "42/reinstall/1"+query, ""); got.Code != 200 ||
		!strings.Contains(got.Body.String(), `"instanceId":43`) || got.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("own replacement: %d %s", got.Code, got.Body.String())
	}
	for _, path := range []string{"43/reinstall/1" + query, "42/reinstall/1?providerId=15&domain=SAMPLE.DOMAIN", "42/reinstall/1?providerId=16&domain=sample.domain"} {
		if got := request(http.MethodGet, path, ""); got.Code != 404 {
			t.Fatalf("wrong scope: %s -> %d %s", path, got.Code, got.Body.String())
		}
	}
	authContext.APITokenID, authContext.APITokenProviderID = 80, 15
	if got := request(http.MethodPost, "43/reinstall"+query, `{"image":"debian:12"}`); got.Code != 404 {
		t.Fatalf("API token posted reinstall: %d %s", got.Code, got.Body.String())
	}
	authContext.APITokenID, authContext.APITokenProviderID, authContext.UserID = 0, 0, 8
	if got := request(http.MethodGet, "42/reinstall/1"+query, ""); got.Code != 404 {
		t.Fatalf("other owner accessed status: %d %s", got.Code, got.Body.String())
	}
}
