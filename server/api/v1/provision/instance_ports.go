package provision

import (
	"net/http"
	"strconv"

	service "oneclickvirt/service/provision"

	"github.com/gin-gonic/gin"
)

type instancePortScope struct {
	actor                  service.Actor
	providerID, instanceID uint
	domain                 string
}

func directInstancePortScope(c *gin.Context) (instancePortScope, bool) {
	actor, ok := operator(c)
	if !ok {
		return instancePortScope{}, false
	}
	if !interactiveOperator(c) || actor.BoundProviderID != 0 {
		writeError(c, service.ErrNotFound)
		return instancePortScope{}, false
	}
	node, nodeErr := strconv.ParseUint(c.Query("providerId"), 10, strconv.IntSize)
	id, idErr := strconv.ParseUint(c.Param("instanceId"), 10, strconv.IntSize)
	domain := c.Query("domain")
	if nodeErr != nil || idErr != nil || node == 0 || id == 0 || domain == "" {
		writeError(c, service.ErrInvalid)
		return instancePortScope{}, false
	}
	return instancePortScope{actor: actor, providerID: uint(node), instanceID: uint(id), domain: domain}, true
}

func ListInstancePorts(c *gin.Context) {
	scope, ok := directInstancePortScope(c)
	if !ok {
		return
	}
	out, err := service.NewDirectPortService().GetInstancePorts(c.Request.Context(), scope.actor, scope.providerID, scope.instanceID, scope.domain)
	if err != nil {
		writeError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"code": 200, "data": out})
}

func CreateInstancePort(c *gin.Context) {
	scope, ok := directInstancePortScope(c)
	if !ok {
		return
	}
	var in service.PortInput
	if !readJSON(c, &in) {
		return
	}
	out, err := service.NewDirectPortService().CreateInstancePort(c.Request.Context(), scope.actor, scope.providerID, scope.instanceID, scope.domain, in)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"code": 200, "data": out})
}

func DeleteInstancePort(c *gin.Context) {
	scope, ok := directInstancePortScope(c)
	if !ok {
		return
	}
	id, err := strconv.ParseUint(c.Param("portId"), 10, strconv.IntSize)
	if err != nil || id == 0 {
		writeError(c, service.ErrNotFound)
		return
	}
	out, err := service.NewDirectPortService().DeleteInstancePort(c.Request.Context(), scope.actor, scope.providerID, scope.instanceID, scope.domain, uint(id))
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"code": 200, "data": out})
}
