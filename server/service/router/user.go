package router

import (
	"oneclickvirt/api/v1/auth"
	"oneclickvirt/api/v1/user"
	"oneclickvirt/middleware"
	authModel "oneclickvirt/model/auth"

	"github.com/gin-gonic/gin"
)

// InitOperatorAccountRouter keeps the current-account endpoints used by the
// admin panel and existing operator API clients. No tenant routes are mounted.
func InitOperatorAccountRouter(router *gin.RouterGroup) {
	account := router.Group("/v1/user")
	account.Use(middleware.RequireAuth(authModel.AuthLevelNormalAdmin))
	account.GET("/info", user.GetUserInfo)
	account.GET("/profile", user.GetUserInfo)
	account.PUT("/profile", middleware.TaskPoolAdmissionGate(), user.UpdateProfile)
	account.PUT("/reset-password", middleware.TaskPoolAdmissionGate(), user.UserResetPassword)
	account.GET("/api-tokens", auth.GetApiTokenList)
	account.POST("/api-tokens", middleware.TaskPoolAdmissionGate(), auth.CreateApiToken)
	account.DELETE("/api-tokens/:id", middleware.TaskPoolAdmissionGate(), auth.DeleteApiToken)
}
