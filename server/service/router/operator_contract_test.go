package router

import (
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestProvisioningOnlyRouteContract(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := SetupRouter()
	routes := make(map[string]bool)
	accountRoutes := map[string]bool{
		"GET /api/v1/user/info": true, "GET /api/v1/user/profile": true,
		"PUT /api/v1/user/profile": true, "PUT /api/v1/user/reset-password": true,
		"GET /api/v1/user/api-tokens": true, "POST /api/v1/user/api-tokens": true,
		"DELETE /api/v1/user/api-tokens/:id": true,
	}
	for _, r := range engine.Routes() {
		key := r.Method + " " + r.Path
		routes[key] = true
		if strings.HasPrefix(r.Path, "/api/v1/user/") && !accountRoutes[key] {
			t.Errorf("unexpected self-service route: %s", key)
		}
		for _, forbidden := range []string{
			"/api/v1/auth/register", "/api/v1/admin/users",
			"/api/v1/admin/invite-codes", "/api/v1/admin/redemption-codes",
			"/api/v1/admin/instances/transfer", "/api/v1/admin/kyc",
		} {
			if r.Path == forbidden || strings.HasPrefix(r.Path, forbidden+"/") {
				t.Errorf("removed route registered: %s", key)
			}
		}
	}
	for _, key := range []string{
		"POST /api/v1/public/init", "POST /api/v1/auth/login",
		"GET /api/v1/user/info", "GET /api/v1/admin/dashboard",
		"POST /api/v1/admin/providers", "GET /api/v1/admin/system-images",
		"POST /api/v1/admin/instances", "DELETE /api/v1/admin/instances/:id",
		"GET /api/v1/admin/tasks", "GET /api/v1/ws/agent",
	} {
		if !routes[key] {
			t.Errorf("missing operator route: %s", key)
		}
	}
}
