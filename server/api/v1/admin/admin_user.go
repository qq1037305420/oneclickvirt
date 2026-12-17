package admin

import (
	"oneclickvirt/middleware"
	"oneclickvirt/model/common"

	"github.com/gin-gonic/gin"
)

// requireAdminOnly 检查是否为管理员用户
func requireAdminOnly(c *gin.Context) bool {
	authCtx, exists := middleware.GetAuthContext(c)
	if !exists {
		common.ResponseWithError(c, common.NewError(common.CodeUnauthorized, "用户未认证"))
		return false
	}

	if authCtx.UserType != "admin" {
		common.ResponseWithError(c, common.NewError(common.CodeForbidden, "此操作仅限管理员执行"))
		return false
	}

	return true
}
