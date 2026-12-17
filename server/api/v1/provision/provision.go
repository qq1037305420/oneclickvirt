package provision

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"oneclickvirt/global"
	"oneclickvirt/middleware"
	"oneclickvirt/model/common"
	service "oneclickvirt/service/provision"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

func operator(c *gin.Context) (service.Actor, bool) {
	auth, ok := middleware.GetAuthContext(c)
	if !ok || auth.UserID == 0 || (auth.UserType != "admin" && auth.UserType != "normal_admin") {
		common.ResponseWithError(c, common.NewError(common.CodeForbidden, "Administrator access required."))
		return service.Actor{}, false
	}
	return service.Actor{OperatorID: auth.UserID, ProviderOwnerID: middleware.GetOwnerAdminID(c), BoundProviderID: auth.APITokenProviderID}, true
}

func writeError(c *gin.Context, err error) {
	var status int
	var code, msg string
	switch {
	case errors.Is(err, service.ErrInvalid):
		status, code, msg = http.StatusBadRequest, "INVALID_PROVISION", err.Error()
	case errors.Is(err, service.ErrConflict):
		status, code, msg = http.StatusConflict, "PROVISION_CONFLICT", "This externalRef or key is already in use. Look up the original request."
	case errors.Is(err, service.ErrNotFound):
		status, code, msg = http.StatusNotFound, "PROVISION_NOT_FOUND", "Provision or provider not found."
	case errors.Is(err, service.ErrTrafficLocked):
		status, code, msg = http.StatusConflict, "TRAFFIC_LOCKED", err.Error()
	case errors.Is(err, service.ErrPasswordResetBusy):
		status, code, msg = http.StatusConflict, "PASSWORD_RESET_BUSY", err.Error()
	case errors.Is(err, service.ErrPortQuota):
		status, code, msg = http.StatusConflict, "PORT_QUOTA", err.Error()
	case errors.Is(err, service.ErrPortOperation):
		status, code, msg = http.StatusConflict, "PORT_OPERATION", err.Error()
	case errors.Is(err, service.ErrInstanceNotReady):
		status, code, msg = http.StatusConflict, "INSTANCE_NOT_READY", err.Error()
	case errors.Is(err, service.ErrMeteringDisabled):
		status, code, msg = http.StatusConflict, "METERING_DISABLED", err.Error()
	case errors.Is(err, service.ErrRejected):
		status, code, msg = http.StatusConflict, "PROVIDER_REJECTED", "The provider did not accept this instance configuration."
	case errors.Is(err, service.ErrQueue), errors.Is(err, service.ErrUnavailable):
		status, code, msg = http.StatusServiceUnavailable, "PROVISION_UNAVAILABLE", "No new request was confirmed. Retry with the same key."
	default:
		status, code, msg = http.StatusInternalServerError, "PROVISION_ERROR", "Unable to read or submit the provisioning request."
	}
	if global.APP_LOG != nil && !errors.Is(err, service.ErrNotFound) && !errors.Is(err, service.ErrInvalid) {
		global.APP_LOG.Warn("provision request rejected", zap.String("code", code), zap.Error(err))
	}
	c.JSON(status, gin.H{"code": status, "msg": msg, "message": msg, "errorCode": code})
}

func respond(c *gin.Context, result service.Result, status int) {
	c.Header("Cache-Control", "no-store")
	if result.Status == "queued" || result.Status == "running" {
		c.Header("Retry-After", "3")
	}
	c.JSON(status, common.Response{Code: http.StatusOK, Data: result, Msg: "success", Message: "success"})
}

func Submit(c *gin.Context) {
	actor, ok := operator(c)
	if !ok {
		return
	}
	var input service.Input
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 8192))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&input); err != nil {
		writeError(c, service.ErrInvalid)
		return
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		writeError(c, service.ErrInvalid)
		return
	}
	result, created, err := service.NewService().Submit(c.Request.Context(), actor, input, c.GetHeader("Idempotency-Key"))
	if err != nil {
		writeError(c, err)
		return
	}
	c.Header("Location", "/api/v1/provisions/"+result.ProvisionID)
	status := http.StatusOK
	if created {
		status = http.StatusAccepted
	}
	respond(c, result, status)
}

func Get(c *gin.Context) {
	actor, ok := operator(c)
	if !ok {
		return
	}
	result, err := service.NewService().Get(c.Request.Context(), actor, c.Param("provisionId"))
	if err != nil {
		writeError(c, err)
		return
	}
	respond(c, result, http.StatusOK)
}

func ByExternalRef(c *gin.Context) {
	actor, ok := operator(c)
	if !ok {
		return
	}
	result, err := service.NewService().ByExternalRef(c.Request.Context(), actor, c.Query("externalRef"))
	if err != nil {
		writeError(c, err)
		return
	}
	respond(c, result, http.StatusOK)
}
