package provision

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"oneclickvirt/global"
	adminModel "oneclickvirt/model/admin"
	"oneclickvirt/model/auth"
	providerModel "oneclickvirt/model/provider"
	provisionModel "oneclickvirt/model/provision"
)

func TestByDomainHTTP(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	raw.SetMaxOpenConns(1)
	previous := global.APP_DB
	global.APP_DB = db
	t.Cleanup(func() { global.APP_DB = previous; _ = raw.Close() })
	if err := db.AutoMigrate(&providerModel.Provider{}, &adminModel.Task{}, &provisionModel.Request{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE instances (id integer, provider_id integer, name text, deleted_at datetime)").Error; err != nil {
		t.Fatal(err)
	}
	provider := providerModel.Provider{ID: 15, Name: "node", Type: "docker", OwnerAdminID: 9}
	job := adminModel.Task{ID: 51, ProviderID: &provider.ID, TaskType: "create", Status: "pending"}
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte("sample.domain")))
	order := provisionModel.Request{ID: "fixture", OperatorID: 9, ProviderID: provider.ID, TaskID: job.ID,
		DomainHash: &hash, ExternalRef: "~internal", ExternalRefHash: "internal", IdempotencyHash: "key", PayloadHash: "body"}
	for _, row := range []any{&provider, &job, &order} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/api/v1/provisions/by-domain", func(c *gin.Context) {
		c.Set("auth_context", &auth.AuthContext{UserID: 9, UserType: "normal_admin"})
		ByDomain(c)
	})
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/provisions/by-domain?providerId=15&domain=sample.domain", nil))
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, `"domain":"sample.domain"`) ||
		!strings.Contains(body, `"status":"queued"`) || strings.Contains(body, "externalRef") ||
		rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("HTTP status=%d body=%s", rec.Code, body)
	}
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/provisions/by-domain?providerId=16&domain=sample.domain", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unauthorized node status=%d body=%s", rec.Code, rec.Body.String())
	}
}
