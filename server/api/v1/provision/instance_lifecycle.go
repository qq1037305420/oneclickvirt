package provision

import (
	"net/http"

	service "oneclickvirt/service/provision"

	"github.com/gin-gonic/gin"
)

// RegisterDirectLifecycleRoutes takes the instance subgroup, not the order
// router; no Provision record is needed for any of these operations.
func RegisterDirectLifecycleRoutes(group *gin.RouterGroup) {
	group.POST("/:instanceId/power", InstancePower)
	group.DELETE("/:instanceId", DeleteInstance)
	group.PUT("/:instanceId/resources", ResizeInstance)
	group.GET("/:instanceId/traffic", GetInstanceTraffic)
	group.PUT("/:instanceId/traffic", SetInstanceTraffic)
}

func InstancePower(c *gin.Context) {
	scope, ok := directInstancePortScope(c)
	if !ok {
		return
	}
	var input struct {
		Action string `json:"action"`
	}
	if !readJSON(c, &input) {
		return
	}
	job, err := service.NewDirectPortService().InstancePower(c.Request.Context(), scope.actor, scope.providerID, scope.instanceID, scope.domain, input.Action)
	if err != nil {
		writeError(c, err)
		return
	}
	if job == 0 {
		msg := "实例已经运行。"
		if input.Action == "stop" {
			msg = "实例已保持停机。"
		}
		c.JSON(http.StatusOK, gin.H{"code": 200, "msg": msg})
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"code": 200, "data": gin.H{"taskId": job}})
}

func DeleteInstance(c *gin.Context) {
	scope, ok := directInstancePortScope(c)
	if !ok {
		return
	}
	if err := service.NewDirectPortService().DeleteInstance(c.Request.Context(), scope.actor, scope.providerID, scope.instanceID, scope.domain); err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"code": 200, "msg": "删除任务已受理。"})
}

func ResizeInstance(c *gin.Context) {
	scope, ok := directInstancePortScope(c)
	if !ok {
		return
	}
	var input service.Resources
	if !readJSON(c, &input) {
		return
	}
	if err := service.NewDirectPortService().ResizeInstance(c.Request.Context(), scope.actor, scope.providerID, scope.instanceID, scope.domain, input); err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 200, "msg": "实例规格已更新。"})
}

func GetInstanceTraffic(c *gin.Context) {
	scope, ok := directInstancePortScope(c)
	if !ok {
		return
	}
	out, err := service.NewDirectPortService().GetInstanceTraffic(c.Request.Context(), scope.actor, scope.providerID, scope.instanceID, scope.domain)
	if err != nil {
		writeError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"code": 200, "data": out})
}

func SetInstanceTraffic(c *gin.Context) {
	scope, ok := directInstancePortScope(c)
	if !ok {
		return
	}
	var input struct {
		Limit *int64 `json:"trafficLimitMB"`
	}
	if !readJSON(c, &input) {
		return
	}
	if input.Limit == nil {
		writeError(c, service.ErrInvalid)
		return
	}
	if err := service.NewDirectPortService().SetInstanceTrafficLimit(c.Request.Context(), scope.actor, scope.providerID, scope.instanceID, scope.domain, *input.Limit); err != nil {
		writeError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"code": 200, "data": gin.H{"limitMB": *input.Limit}})
}
