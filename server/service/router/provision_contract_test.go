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
		"GET /api/v1/provisions/ping",
		"POST /api/v1/provision-tokens",
		"GET /api/v1/provision-tokens",
		"DELETE /api/v1/provision-tokens/:id",
		"GET /api/v1/provisions/:provisionId/access",
		"GET /api/v1/provisions/:provisionId/ports",
		"POST /api/v1/provisions/:provisionId/ports",
		"DELETE /api/v1/provisions/:provisionId/ports/:portId",
		"GET /api/v1/provisions/:provisionId/domains",
		"POST /api/v1/provisions/:provisionId/domains",
		"GET /api/v1/provisions/:provisionId/domains/verification",
		"DELETE /api/v1/provisions/:provisionId/domains/:domainId",
		"POST /api/v1/provisions/:provisionId/reinstall",
		"GET /api/v1/provisions/:provisionId/reinstall/:taskId",
		"POST /api/v1/provisions/:provisionId/password-reset",
		"GET /api/v1/provisions/:provisionId/password-reset/:taskId",
		"POST /api/v1/provisions/:provisionId/power",
		"PUT /api/v1/provisions/:provisionId/resources",
		"DELETE /api/v1/provisions/:provisionId",
		"GET /api/v1/provisions/:provisionId",
		"GET /api/v1/provisions/by-external-ref",
		"GET /api/v1/provisions/:provisionId/traffic",
		"PUT /api/v1/provisions/:provisionId/traffic",
		"POST /api/v1/provisions/:provisionId/stop",
		"POST /api/v1/admin/instances",
		"GET /api/v1/admin/tasks/:taskId",
		"GET /api/v1/admin/instances/:id",
	} {
		if !found[key] {
			t.Errorf("missing route %s", key)
		}
	}
	for _, blocked := range []string{
		"POST /api/v1/provisions/:provisionId/console",
		"POST /api/v1/public/provision-console/:instanceId/session",
		"GET /api/v1/public/provision-console/:instanceId/ws",
	} {
		if found[blocked] {
			t.Errorf("must not expose the retired route: %s", blocked)
		}
	}
}
