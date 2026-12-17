package provision

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	service "oneclickvirt/service/provision"
)

func RegisterDirectPasswordRoutes(group *gin.RouterGroup) {
	group.POST("/:instanceId/password-reset", resetInstancePassword)
	group.GET("/:instanceId/password-reset/:taskId", instancePasswordResetStatus)
	group.GET("/:instanceId/access", instanceGuestPassword)
}

func resetInstancePassword(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	scope, ok := directInstancePortScope(c)
	if !ok {
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if !readJSON(c, &req) {
		return
	}
	result, err := service.NewDirectPortService().ResetInstancePassword(c.Request.Context(), scope.actor, scope.providerID, scope.instanceID, scope.domain, req.Password)
	if err != nil {
		writeError(c, err)
		return
	}
	status := http.StatusOK
	if result.Status != "succeeded" {
		status = http.StatusAccepted
		c.Header("Retry-After", "2")
	}
	c.JSON(status, gin.H{"code": 200, "data": result})
}

func instancePasswordResetStatus(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	scope, ok := directInstancePortScope(c)
	if !ok {
		return
	}
	id, err := strconv.ParseUint(c.Param("taskId"), 10, strconv.IntSize)
	if err != nil || id == 0 {
		writeError(c, service.ErrNotFound)
		return
	}
	result, err := service.NewDirectPortService().GetInstancePasswordReset(c.Request.Context(), scope.actor, scope.providerID, scope.instanceID, scope.domain, uint(id))
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 200, "data": result})
}

func instanceGuestPassword(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	scope, ok := directInstancePortScope(c)
	if !ok {
		return
	}
	result, err := service.NewDirectPortService().InstanceGuestPassword(c.Request.Context(), scope.actor, scope.providerID, scope.instanceID, scope.domain)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 200, "data": result})
}
