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
	group.GET("/ping", provision.Ping)
	group.GET("/by-external-ref", provision.ByExternalRef)
	group.GET("/by-domain", provision.ByDomain)
	instances := group.Group("/instances")
	instances.GET("/:instanceId/ports", provision.ListInstancePorts)
	instances.POST("/:instanceId/ports", provision.CreateInstancePort)
	instances.DELETE("/:instanceId/ports/:portId", provision.DeleteInstancePort)
	provision.RegisterDirectLifecycleRoutes(instances)
	provision.RegisterDirectPasswordRoutes(instances)
	provision.RegisterDirectReinstallRoutes(instances)
	provision.RegisterDirectDomainRoutes(instances)
	provision.RegisterDirectIPv6Routes(instances)
	group.GET("/:provisionId", provision.Get)
	group.GET("/:provisionId/traffic", provision.GetTraffic)
	group.PUT("/:provisionId/traffic", provision.SetTrafficLimit)
	group.POST("/:provisionId/stop", provision.Stop)

	group.POST("/:provisionId/power", provision.Power)
	group.DELETE("/:provisionId", provision.Delete)
	group.PUT("/:provisionId/resources", provision.Resize)
	group.GET("/:provisionId/access", provision.Access)
	group.GET("/:provisionId/domains", provision.ListDomains)
	group.POST("/:provisionId/domains", provision.CreateDomain)
	group.GET("/:provisionId/domains/verification", provision.DomainVerification)
	group.DELETE("/:provisionId/domains/:domainId", provision.DeleteDomain)
	group.POST("/:provisionId/reinstall", provision.Reinstall)
	group.GET("/:provisionId/reinstall/:taskId", provision.ReinstallStatus)
	group.GET("/:provisionId/ports", provision.ListPorts)
	group.POST("/:provisionId/ports", provision.CreatePort)
	group.DELETE("/:provisionId/ports/:portId", provision.DeletePort)
	group.POST("/:provisionId/password-reset", provision.ResetPassword)
	group.GET("/:provisionId/password-reset/:taskId", provision.PasswordResetStatus)

	tokens := router.Group("/v1/provision-tokens")
	tokens.Use(middleware.DatabaseHealthCheck(), middleware.RequireAuth(authModel.AuthLevelNormalAdmin))
	tokens.POST("", provision.CreateToken)
	tokens.GET("", provision.ListTokens)
	tokens.DELETE("/:id", provision.RevokeToken)
}
