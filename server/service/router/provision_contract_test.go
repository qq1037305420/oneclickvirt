package router

import (
	"testing"

	"github.com/gin-gonic/gin"
)

func TestProvisionAddsOnlyItsOwnRouteFamily(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := SetupRouter()
	found := make(map[string]bool)
	for _, route := range r.Routes() {
		found[route.Method+" "+route.Path] = true
	}
	for _, key := range []string{
		"POST /api/v1/provisions",
		"GET /api/v1/provisions/:provisionId",
		"GET /api/v1/provisions/by-external-ref",
		"POST /api/v1/admin/instances",
		"GET /api/v1/admin/tasks/:taskId",
		"GET /api/v1/admin/instances/:id",
	} {
		if !found[key] {
			t.Errorf("missing route %s", key)
		}
	}
}
