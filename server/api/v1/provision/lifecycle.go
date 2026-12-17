package provision

import (
	"encoding/json"
	"github.com/gin-gonic/gin"
	"io"
	"net/http"
	service "oneclickvirt/service/provision"
)

func readJSON(c *gin.Context, dest any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 2048))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dest); err != nil {
		writeError(c, service.ErrInvalid)
		return false
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		writeError(c, service.ErrInvalid)
		return false
	}
	return true
}

func Ping(c *gin.Context) {
	actor, ok := operator(c)
	if !ok {
		return
	}
	if actor.BoundProviderID == 0 {
		if !interactiveOperator(c) {
			writeError(c, service.ErrNotFound)
			return
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, gin.H{"code": 200, "data": gin.H{"authenticated": true}})
		return
	}
	if err := service.NewService().CheckTokenNode(c.Request.Context(), actor); err != nil {
		writeError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"code": 200, "data": gin.H{"providerId": actor.BoundProviderID}})
}

func Power(c *gin.Context) {
	actor, ok := operator(c)
	if !ok {
		return
	}
	var req struct {
		Action string `json:"action"`
	}
	if !readJSON(c, &req) {
		return
	}
	job, err := service.NewService().Power(c.Request.Context(), actor, c.Param("provisionId"), req.Action)
	if err != nil {
		writeError(c, err)
		return
	}
	if job == 0 {
		c.JSON(http.StatusOK, gin.H{"code": 200, "msg": "Instance is already running."})
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"code": 200, "msg": "Power task accepted.", "data": gin.H{"taskId": job}})
}

func Delete(c *gin.Context) {
	actor, ok := operator(c)
	if !ok {
		return
	}
	queued, err := service.NewService().Delete(c.Request.Context(), actor, c.Param("provisionId"))
	if err != nil {
		writeError(c, err)
		return
	}
	if queued {
		c.JSON(http.StatusAccepted, gin.H{"code": 200, "msg": "Delete task accepted."})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 200, "msg": "Instance is already absent."})
}

func Resize(c *gin.Context) {
	actor, ok := operator(c)
	if !ok {
		return
	}
	var req service.Resources
	if !readJSON(c, &req) {
		return
	}
	if err := service.NewService().Resize(c.Request.Context(), actor, c.Param("provisionId"), req); err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 200, "msg": "Instance specification updated."})
}

func Access(c *gin.Context) {
	actor, ok := billingOperator(c)
	if !ok {
		return
	}
	c.Header("Cache-Control", "no-store")
	out, err := service.NewService().GuestPassword(c.Request.Context(), actor, c.Param("provisionId"))
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 200, "data": out})
}
