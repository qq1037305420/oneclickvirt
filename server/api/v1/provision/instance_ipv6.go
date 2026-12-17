package provision

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	service "oneclickvirt/service/provision"
	"oneclickvirt/service/task"
)

func RegisterDirectIPv6Routes(group *gin.RouterGroup) {
	group.GET("/:instanceId/ipv6", instanceIPv6)
	group.POST("/:instanceId/ipv6", applyInstanceIPv6)
}

func instanceIPv6(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	scope, ok := directInstancePortScope(c)
	if !ok {
		return
	}
	result, err := service.NewDirectPortService().InstanceIPv6(c.Request.Context(), scope.actor, scope.providerID, scope.instanceID, scope.domain)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 200, "data": result})
}

func applyInstanceIPv6(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	scope, ok := directInstancePortScope(c)
	if !ok {
		return
	}
	result, err := service.NewDirectPortService().ApplyInstanceIPv6(c.Request.Context(), scope.actor, scope.providerID, scope.instanceID, scope.domain)
	if err != nil {
		if errors.Is(err, task.ErrIPv6Unavailable) || errors.Is(err, task.ErrIPv6Busy) {
			message := result.Message
			if message == "" {
				message = err.Error()
			}
			c.JSON(http.StatusConflict, gin.H{"code": 409, "message": message})
			return
		}
		writeError(c, err)
		return
	}
	status := http.StatusOK
	if result.Status == "queued" || result.Status == "running" {
		status = http.StatusAccepted
		c.Header("Retry-After", "2")
	}
	c.JSON(status, gin.H{"code": 200, "data": result})
}
