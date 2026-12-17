package provision

import (
	"fmt"

	service "oneclickvirt/service/provision"

	"github.com/gin-gonic/gin"
)

func RegisterDirectDomainRoutes(group *gin.RouterGroup) {
	group.GET("/:instanceId/domains", listInstanceDomains)
	group.GET("/:instanceId/domains/verification", verifyInstanceDomain)
	group.POST("/:instanceId/domains", createInstanceDomain)
	group.DELETE("/:instanceId/domains/:domainId", deleteInstanceDomain)
}

func directDomainScope(c *gin.Context) (*service.Instance, uint, string) {
	scope, ok := directInstancePortScope(c)
	if !ok {
		return nil, 0, ""
	}
	vm, userID, err := service.NewDirectPortService().DirectDomainTarget(c.Request.Context(), scope.actor, scope.providerID, scope.instanceID, scope.domain)
	if err != nil {
		writeError(c, err)
		return nil, 0, ""
	}
	c.Header("Cache-Control", "no-store")
	return &vm, userID, fmt.Sprintf("direct:%d:%d:%d:%d", scope.actor.OperatorID, vm.ProviderID, vm.ID, userID)
}

func listInstanceDomains(c *gin.Context) {
	if vm, owner, _ := directDomainScope(c); vm != nil {
		listDomains(c, vm, owner)
	}
}

func verifyInstanceDomain(c *gin.Context) {
	if vm, _, challengeScope := directDomainScope(c); vm != nil {
		domainVerification(c, challengeScope)
	}
}

func createInstanceDomain(c *gin.Context) {
	if vm, owner, challengeScope := directDomainScope(c); vm != nil {
		createDomain(c, vm, owner, challengeScope)
	}
}

func deleteInstanceDomain(c *gin.Context) {
	if vm, owner, _ := directDomainScope(c); vm != nil {
		deleteDomain(c, vm, owner)
	}
}
