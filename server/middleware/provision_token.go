package middleware

import (
	"github.com/gin-gonic/gin"
	"net/http"
	"oneclickvirt/model/auth"
	"strings"
)

// Explicit method/route pairs keep a service token out of legacy admin routes,
// login/console routes, token management and any future Provision routes.
func allowsProvisionAPIToken(c *gin.Context, raw string, actor *auth.AuthContext) bool {
	if actor.APITokenPurpose != auth.APITokenPurposeProvision || actor.APITokenProviderID == 0 ||
		strings.TrimSpace(c.GetHeader("Authorization")) != "Bearer "+raw {
		return false
	}
	switch c.Request.Method + " " + c.FullPath() {
	case http.MethodGet + " /api/v1/provisions/ping",
		http.MethodPost + " /api/v1/provisions",
		http.MethodGet + " /api/v1/provisions/by-external-ref",
		http.MethodGet + " /api/v1/provisions/by-domain",
		http.MethodGet + " /api/v1/provisions/:provisionId",
		http.MethodGet + " /api/v1/provisions/:provisionId/traffic",
		http.MethodPut + " /api/v1/provisions/:provisionId/traffic",
		http.MethodPost + " /api/v1/provisions/:provisionId/stop",
		http.MethodPost + " /api/v1/provisions/:provisionId/power",
		http.MethodDelete + " /api/v1/provisions/:provisionId",
		http.MethodPut + " /api/v1/provisions/:provisionId/resources",
		http.MethodPost + " /api/v1/provisions/:provisionId/password-reset",
		http.MethodGet + " /api/v1/provisions/:provisionId/password-reset/:taskId",
		http.MethodGet + " /api/v1/provisions/:provisionId/ports",
		http.MethodPost + " /api/v1/provisions/:provisionId/ports",
		http.MethodDelete + " /api/v1/provisions/:provisionId/ports/:portId",
		http.MethodPost + " /api/v1/provisions/:provisionId/reinstall",
		http.MethodGet + " /api/v1/provisions/:provisionId/reinstall/:taskId",
		http.MethodGet + " /api/v1/provisions/:provisionId/domains",
		http.MethodPost + " /api/v1/provisions/:provisionId/domains",
		http.MethodGet + " /api/v1/provisions/:provisionId/domains/verification",
		http.MethodDelete + " /api/v1/provisions/:provisionId/domains/:domainId",
		http.MethodGet + " /api/v1/provisions/:provisionId/access":
		return true
	}
	return false
}
