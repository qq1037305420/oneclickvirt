package provision

import (
	"net/http"
	"strconv"

	domainModel "oneclickvirt/model/domain"
	"oneclickvirt/service/domain"
	service "oneclickvirt/service/provision"

	"github.com/gin-gonic/gin"
)

type provisionDomain struct {
	ID           uint   `json:"id"`
	DomainName   string `json:"domainName"`
	InternalPort int    `json:"internalPort"`
	Protocol     string `json:"protocol"`
	Status       string `json:"status"`
}

func provisionDomainView(row domainModel.Domain) provisionDomain {
	return provisionDomain{row.ID, row.DomainName, row.InternalPort, row.Protocol, row.Status}
}

func domainInstance(c *gin.Context) (*service.Instance, string) {
	actor, ok := billingOperator(c)
	if !ok {
		return nil, ""
	}
	result, err := service.NewService().Get(c.Request.Context(), actor, c.Param("provisionId"))
	if err != nil {
		writeError(c, err)
		return nil, ""
	}
	if result.Status != "succeeded" || result.Instance == nil || result.Instance.ProviderID != actor.BoundProviderID {
		writeError(c, service.ErrInstanceNotReady)
		return nil, ""
	}
	c.Header("Cache-Control", "no-store")
	return result.Instance, result.ProvisionID
}

func ListDomains(c *gin.Context) {
	vm, _ := domainInstance(c)
	if vm == nil {
		return
	}
	listDomains(c, vm, 0)
}

func listDomains(c *gin.Context, vm *service.Instance, userID uint) {
	domains, err := (&domain.Service{}).GetInstanceDomains(vm.ID)
	if err != nil {
		writeError(c, err)
		return
	}
	items := make([]provisionDomain, 0, len(domains))
	for _, row := range domains {
		if row.UserID == userID && row.ProviderID == vm.ProviderID {
			items = append(items, provisionDomainView(row))
		}
	}
	c.JSON(http.StatusOK, gin.H{"code": 200, "data": items})
}

func DomainVerification(c *gin.Context) {
	vm, scope := domainInstance(c)
	if vm == nil {
		return
	}
	domainVerification(c, scope)
}

func domainVerification(c *gin.Context, scope string) {
	challenge, err := (&domain.Service{}).GetProvisionDomainVerification(scope, c.Query("domainName"))
	if err != nil {
		writeError(c, service.ErrInvalid)
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 200, "data": challenge})
}

func CreateDomain(c *gin.Context) {
	vm, scope := domainInstance(c)
	if vm == nil {
		return
	}
	createDomain(c, vm, 0, scope)
}

func createDomain(c *gin.Context, vm *service.Instance, userID uint, scope string) {
	var req struct {
		DomainName   string `json:"domainName"`
		InternalPort int    `json:"internalPort"`
		Protocol     string `json:"protocol"`
	}
	if !readJSON(c, &req) {
		return
	}
	row, err := (&domain.Service{}).CreateBoundInstanceDomain(userID, vm.ID, vm.ProviderID, scope, req.DomainName, req.Protocol, req.InternalPort)
	if err != nil {
		if row != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "msg": "Domain saved but proxy configuration has not been applied; check domain status.", "data": provisionDomainView(*row)})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "Domain not created: check domain name, TXT verification, node settings and quota."})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"code": 200, "data": provisionDomainView(*row)})
}

func DeleteDomain(c *gin.Context) {
	vm, _ := domainInstance(c)
	if vm == nil {
		return
	}
	deleteDomain(c, vm, 0)
}

func deleteDomain(c *gin.Context, vm *service.Instance, userID uint) {
	id, err := strconv.ParseUint(c.Param("domainId"), 10, strconv.IntSize)
	if err != nil || id == 0 {
		writeError(c, service.ErrNotFound)
		return
	}
	if err := (&domain.Service{}).DeleteBoundInstanceDomain(userID, vm.ID, vm.ProviderID, uint(id)); err != nil {
		c.JSON(http.StatusConflict, gin.H{"code": 409, "msg": "Domain unavailable or proxy removal not yet confirmed."})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 200})
}
