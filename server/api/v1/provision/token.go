package provision

import (
	"github.com/gin-gonic/gin"
	"net/http"
	"oneclickvirt/middleware"
	"oneclickvirt/model/common"
	service "oneclickvirt/service/provision"
	"strconv"
	"strings"
)

func interactiveTokenManager(c *gin.Context) (service.Actor, bool) {
	actor, ok := operator(c)
	if !ok {
		return service.Actor{}, false
	}
	auth, _ := middleware.GetAuthContext(c)
	header := strings.TrimSpace(c.GetHeader("Authorization"))
	if auth.APITokenID != 0 || !strings.HasPrefix(header, "Bearer ") {
		common.ResponseWithError(c, common.NewError(common.CodeForbidden, "Sign in as an administrator to manage Provision tokens."))
		return service.Actor{}, false
	}
	c.Header("Cache-Control", "no-store")
	return actor, true
}

func CreateToken(c *gin.Context) {
	actor, ok := interactiveTokenManager(c)
	if !ok {
		return
	}
	var req service.TokenInput
	if !readJSON(c, &req) {
		return
	}
	auth, _ := middleware.GetAuthContext(c)
	token, raw, err := service.NewService().CreateToken(c.Request.Context(), actor, auth.Username, auth.UserType, req)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"code": 200, "data": struct {
		service.TokenInfo
		Token string `json:"token"`
	}{token, raw}})
}

func ListTokens(c *gin.Context) {
	actor, ok := interactiveTokenManager(c)
	if !ok {
		return
	}
	tokens, err := service.NewService().ListTokens(c.Request.Context(), actor)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 200, "data": tokens})
}

func RevokeToken(c *gin.Context) {
	actor, ok := interactiveTokenManager(c)
	if !ok {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		writeError(c, service.ErrInvalid)
		return
	}
	if err := service.NewService().RevokeToken(c.Request.Context(), actor, uint(id)); err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 200, "msg": "Token revoked."})
}
