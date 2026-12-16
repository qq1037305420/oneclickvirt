package provision

import (
	"github.com/gin-gonic/gin"
	"net/http"
	"net/http/httptest"
	"oneclickvirt/model/auth"
	"testing"
)

func TestManageTokensRequiresInteractiveHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name, header string
		apiID        uint
		allowed      bool
	}{
		{"admin header", "Bearer signed-admin-session", 0, true},
		{"URL token", "", 0, false},
		{"legacy API token", "Bearer legacy-api-token", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/provision-tokens?token=fake", nil)
			c.Request.Header.Set("Authorization", tc.header)
			c.Set("auth_context", &auth.AuthContext{UserID: 8, UserType: "admin", APITokenID: tc.apiID})
			if _, allowed := interactiveTokenManager(c); allowed != tc.allowed {
				t.Fatalf("allowed=%t want %t", allowed, tc.allowed)
			}
			if tc.allowed && recorder.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("credential response can be cached")
			}
		})
	}
}
