package provision

import (
	"net/http"

	"github.com/gin-gonic/gin"
	adminModel "oneclickvirt/model/admin"
	instanceService "oneclickvirt/service/admin/instance"
	service "oneclickvirt/service/provision"
	"oneclickvirt/service/task"
)

func GetTraffic(c *gin.Context) {
	actor, ok := operator(c)
	if !ok {
		return
	}
	out, err := service.NewService().GetTraffic(c.Request.Context(), actor, c.Param("provisionId"))
	if err != nil {
		writeError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"code": 200, "data": out})
}

func SetTrafficLimit(c *gin.Context) {
	actor, ok := operator(c)
	if !ok {
		return
	}
	var body struct {
		Limit *int64 `json:"trafficLimitMB"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 512)
	if c.ShouldBindJSON(&body) != nil || body.Limit == nil {
		writeError(c, service.ErrInvalid)
		return
	}
	if err := service.NewService().SetTrafficLimit(c.Request.Context(), actor, c.Param("provisionId"), *body.Limit); err != nil {
		writeError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"code": 200, "data": gin.H{"limitMB": *body.Limit}})
}

// Stop keeps an already traffic-stopped instance off across the next reset,
// while reusing the ordinary instance stop task for a running instance.
func Stop(c *gin.Context) {
	actor, ok := operator(c)
	if !ok {
		return
	}
	svc := service.NewService()
	ctx := c.Request.Context()
	id := c.Param("provisionId")
	result, err := svc.Get(ctx, actor, id)
	if err != nil {
		writeError(c, err)
		return
	}
	if result.Instance == nil || result.Status != "succeeded" {
		writeError(c, service.ErrInstanceNotReady)
		return
	}
	if result.Instance.Status == "stopped" {
		stopped, err := svc.KeepStopped(ctx, actor, id)
		if err != nil {
			writeError(c, err)
			return
		}
		if !stopped {
			writeError(c, service.ErrInstanceNotReady)
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 200, "msg": "实例已保持停机。"})
		return
	}
	taskID, err := instanceService.NewService(task.GetTaskService()).InstanceActionWithTask(result.Instance.ID,
		adminModel.InstanceActionRequest{Action: "stop"}, actor.ProviderOwnerID)
	if err != nil {
		writeError(c, service.ErrInstanceNotReady)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"code": 200, "msg": "停机任务已受理。", "data": gin.H{"taskId": taskID}})
}
