package provision

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	service "oneclickvirt/service/provision"
)

func ListPorts(c *gin.Context) {
	actor, ok := billingOperator(c)
	if !ok {
		return
	}
	out, err := service.NewService().GetPorts(c.Request.Context(), actor, c.Param("provisionId"))
	if err != nil {
		writeError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"code": 200, "data": out})
}
func CreatePort(c *gin.Context) {
	actor, ok := billingOperator(c)
	if !ok {
		return
	}
	var in service.PortInput
	if !readJSON(c, &in) {
		return
	}
	out, err := service.NewService().CreatePort(c.Request.Context(), actor, c.Param("provisionId"), in)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"code": 200, "data": out})
}
func DeletePort(c *gin.Context) {
	actor, ok := billingOperator(c)
	if !ok {
		return
	}
	id, err := strconv.ParseUint(c.Param("portId"), 10, strconv.IntSize)
	if err != nil || id == 0 {
		writeError(c, service.ErrNotFound)
		return
	}
	out, err := service.NewService().DeletePort(c.Request.Context(), actor, c.Param("provisionId"), uint(id))
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"code": 200, "data": out})
}
