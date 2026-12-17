package provision

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	service "oneclickvirt/service/provision"
)

// RegisterDirectReinstallRoutes registers under the authenticated /instances group.
func RegisterDirectReinstallRoutes(group *gin.RouterGroup) {
	group.POST("/:instanceId/reinstall", reinstallInstance)
	group.GET("/:instanceId/reinstall/:taskId", instanceReinstallStatus)
}

func reinstallInstance(c *gin.Context) {
	scope, ok := directInstancePortScope(c)
	if !ok {
		return
	}
	var req struct {
		Image string `json:"image"`
	}
	if !readJSON(c, &req) {
		return
	}
	out, err := service.NewDirectPortService().ReinstallInstance(c.Request.Context(), scope.actor, scope.providerID, scope.instanceID, scope.domain, req.Image)
	if err != nil {
		writeError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Header("Retry-After", "2")
	c.JSON(http.StatusAccepted, gin.H{"code": 200, "data": out})
}

func instanceReinstallStatus(c *gin.Context) {
	scope, ok := directInstancePortScope(c)
	if !ok {
		return
	}
	id, err := strconv.ParseUint(c.Param("taskId"), 10, strconv.IntSize)
	if err != nil || id == 0 {
		writeError(c, service.ErrNotFound)
		return
	}
	out, err := service.NewDirectPortService().InstanceReinstallStatus(c.Request.Context(), scope.actor, scope.providerID, scope.instanceID, scope.domain, uint(id))
	if err != nil {
		writeError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"code": 200, "data": out})
}
