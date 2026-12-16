package router

import (
	"oneclickvirt/api/v1/provision"
	"oneclickvirt/middleware"
	authModel "oneclickvirt/model/auth"

	"github.com/gin-gonic/gin"
)

func InitProvisionRouter(router *gin.RouterGroup) {
	group := router.Group("/v1/provisions")
	group.Use(middleware.DatabaseHealthCheck(), middleware.RequireAuth(authModel.AuthLevelNormalAdmin))
	group.POST("", provision.Submit)
	group.GET("/by-external-ref", provision.ByExternalRef)
	group.GET("/:provisionId", provision.Get)
	group.GET("/:provisionId/traffic", provision.GetTraffic)
	group.PUT("/:provisionId/traffic", provision.SetTrafficLimit)
	group.POST("/:provisionId/stop", provision.Stop)

}
