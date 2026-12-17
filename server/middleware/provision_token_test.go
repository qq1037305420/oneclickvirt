package middleware

import (
	"crypto/sha256"
	"encoding/hex"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"net/http/httptest"
	"oneclickvirt/global"
	authModel "oneclickvirt/model/auth"
	"oneclickvirt/model/permission"
	userModel "oneclickvirt/model/user"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNodeProvisionTokenRouteAndHeaderPolicy(t *testing.T) {
	t.Setenv("JWT_SIGNING_KEY", "fixture-provision-token")
	var dialector gorm.Dialector = sqlite.Open(filepath.Join(t.TempDir(), "auth.db"))
	// Optional disposable PostgreSQL database for end-to-end auth/migration smoke.
	if dsn := os.Getenv("ONECLICKVIRT_TEST_PROVISION_POSTGRES"); dsn != "" {
		dialector = postgres.Open(dsn)
	}
	db, err := gorm.Open(dialector, &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&authModel.ApiToken{}, &userModel.User{}, &permission.UserPermission{}); err != nil {
		t.Fatal(err)
	}
	previous, oldLog := global.APP_DB, global.APP_LOG
	global.APP_DB, global.APP_LOG = db, zap.NewNop()
	t.Cleanup(func() { global.APP_DB, global.APP_LOG = previous, oldLog; sqlDB, _ := db.DB(); sqlDB.Close() })
	owner := userModel.User{Username: "mofang-fixture", Password: "not-a-real-password", UserType: "normal_admin", Status: 1}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatal(err)
	}
	raw := strings.Repeat("b", 64)
	hash := sha256.Sum256([]byte(raw))
	expires := time.Now().Add(time.Hour)
	token := authModel.ApiToken{UserID: owner.ID, UserType: owner.UserType, Username: owner.Username,
		Name: "fixture", Token: hex.EncodeToString(hash[:]), Purpose: authModel.APITokenPurposeProvision, ProviderID: 8, ExpiresAt: &expires}
	if err := db.Create(&token).Error; err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	protected := engine.Group("/api/v1", RequireAuth(authModel.AuthLevelNormalAdmin))
	handler := func(c *gin.Context) {
		actor, ok := GetAuthContext(c)
		if !ok || actor.APITokenProviderID != 8 || actor.APITokenID != token.ID {
			t.Error("missing service identity")
		}
		c.Status(204)
	}
	protected.GET("/provisions/ping", handler)
	protected.POST("/provisions", handler)
	protected.GET("/provisions/:provisionId/access", handler)
	protected.POST("/provisions/:provisionId/password-reset", handler)
	protected.GET("/provisions/:provisionId/password-reset/:taskId", handler)
	protected.PUT("/provisions/:provisionId/password-reset", handler)
	protected.PUT("/admin/instances/:id/reset-password", handler)
	protected.POST("/provisions/:provisionId/stop", handler)
	protected.GET("/admin/instances/:id/console/ws", handler)
	protected.POST("/admin/providers/:id/exec", handler)
	protected.POST("/provision-tokens", handler)
	protected.POST("/provisions/:provisionId/future", handler)
	check := func(method, path string, header bool, want int) {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		if header {
			req.Header.Set("Authorization", "Bearer "+raw)
		}
		res := httptest.NewRecorder()
		engine.ServeHTTP(res, req)
		if res.Code != want {
			t.Errorf("%s %s = %d, want %d: %s", method, strings.Split(path, "?")[0], res.Code, want, res.Body.String())
		}
	}
	check("GET", "/api/v1/provisions/ping", true, 204)
	check("POST", "/api/v1/provisions", true, 204)
	check("GET", "/api/v1/provisions/a/access", true, 204)
	check("POST", "/api/v1/provisions/a/password-reset", true, 204)
	check("GET", "/api/v1/provisions/a/password-reset/10", true, 204)
	check("PUT", "/api/v1/provisions/a/password-reset", true, 403)
	check("PUT", "/api/v1/admin/instances/42/reset-password", true, 403)
	check("POST", "/api/v1/provisions/a/stop", true, 204)
	check("GET", "/api/v1/admin/instances/42/console/ws", true, 403)
	check("POST", "/api/v1/admin/providers/8/exec", true, 403)
	check("POST", "/api/v1/provision-tokens", true, 403)
	check("POST", "/api/v1/provisions/a/future", true, 403)
	check("GET", "/api/v1/provisions/ping?token="+raw, false, 403)
	if err := db.Model(&owner).Update("user_type", "user").Error; err != nil {
		t.Fatal(err)
	}
	check("GET", "/api/v1/provisions/ping", true, 401)
	if err := db.Model(&owner).Update("user_type", "normal_admin").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Unscoped().Delete(&token).Error; err != nil {
		t.Fatal(err)
	}
	check("GET", "/api/v1/provisions/ping", true, 401)
}
