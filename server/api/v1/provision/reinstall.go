package provision

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	service "oneclickvirt/service/provision"
)

func Reinstall(c *gin.Context) {
	actor, ok := billingOperator(c)
	if !ok {
		return
	}
	var body struct {
		Image string `json:"image"`
	}
	if !readJSON(c, &body) {
		return
	}
	out, err := service.NewService().Reinstall(c.Request.Context(), actor, c.Param("provisionId"), body.Image)
	if err != nil {
		writeError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Header("Retry-After", "2")
	c.JSON(http.StatusAccepted, gin.H{"code": 200, "data": out})
}
func ReinstallStatus(c *gin.Context) {
	actor, ok := billingOperator(c)
	if !ok {
		return
	}
	id, err := strconv.ParseUint(c.Param("taskId"), 10, strconv.IntSize)
	if err != nil {
		writeError(c, service.ErrNotFound)
		return
	}
	out, err := service.NewService().ReinstallStatus(c.Request.Context(), actor, c.Param("provisionId"), uint(id))
	if err != nil {
		writeError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"code": 200, "data": out})
}
