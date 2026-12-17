package provision

import (
	"net/http"
	"strconv"

	service "oneclickvirt/service/provision"

	"github.com/gin-gonic/gin"
)

func ResetPassword(c *gin.Context) {
	actor, ok := billingOperator(c)
	if !ok {
		return
	}
	c.Header("Cache-Control", "no-store")
	var req struct {
		Password string `json:"password"`
	}
	if !readJSON(c, &req) {
		return
	}
	result, err := service.NewService().ResetPassword(c.Request.Context(), actor, c.Param("provisionId"), req.Password)
	if err != nil {
		writeError(c, err)
		return
	}
	status := http.StatusAccepted
	if result.Status == "succeeded" {
		status = http.StatusOK
	}
	if status == http.StatusAccepted {
		c.Header("Retry-After", "2")
	}
	c.JSON(status, gin.H{"code": 200, "data": result})
}

func PasswordResetStatus(c *gin.Context) {
	actor, ok := billingOperator(c)
	if !ok {
		return
	}
	c.Header("Cache-Control", "no-store")
	id, err := strconv.ParseUint(c.Param("taskId"), 10, strconv.IntSize)
	if err != nil {
		writeError(c, service.ErrNotFound)
		return
	}
	result, err := service.NewService().GetPasswordReset(c.Request.Context(), actor, c.Param("provisionId"), uint(id))
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 200, "data": result})
}
