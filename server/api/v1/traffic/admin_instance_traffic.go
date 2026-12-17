package traffic

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"oneclickvirt/global"
	"oneclickvirt/middleware"
	"oneclickvirt/model/common"
	"oneclickvirt/model/provider"
	trafficservice "oneclickvirt/service/traffic"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const maxInstanceQuotaMiB = 1 << 40

var errInstanceMeteringDisabled = errors.New("请先在节点上启用流量计量")

type adminInstanceTrafficRow struct {
	ID                  uint       `json:"id"`
	Name                string     `json:"name"`
	ProviderName        string     `json:"providerName"`
	LimitMB             int64      `json:"limitMB"`
	UsedMB              *float64   `json:"usedMB"`
	MeteringEnabled     bool       `json:"meteringEnabled"`
	InstanceLimited     bool       `json:"instanceLimited"`
	InstanceLimitReason string     `json:"instanceLimitReason"`
	NodeLimited         bool       `json:"nodeLimited"`
	TrafficResetDay     *int       `json:"-"`
	ResetsAt            *time.Time `json:"resetsAt"`
}

func trafficProviderScope(db *gorm.DB, owner uint) *gorm.DB {
	q := db.Model(&provider.Provider{}).Select("id")
	if owner != 0 {
		q = q.Where("owner_admin_id = ?", owner)
	}
	return q
}

// ListInstanceTraffic returns only traffic fields, not instance credentials.
func (api *AdminTrafficAPI) ListInstanceTraffic(c *gin.Context) {
	var req struct {
		Name     string `form:"name" binding:"max=128"`
		Page     int    `form:"page" binding:"omitempty,gte=1,lte=1000000"`
		PageSize int    `form:"pageSize" binding:"omitempty,gte=1,lte=100"`
	}
	if err := c.ShouldBindQuery(&req); err != nil {
		common.ResponseWithError(c, common.NewError(common.CodeValidationError, "无效的分页或实例名称"))
		return
	}
	if req.Page == 0 {
		req.Page = 1
	}
	if req.PageSize == 0 {
		req.PageSize = 20
	}
	db := global.APP_DB.WithContext(c.Request.Context())
	q := db.Table("instances i").Joins("JOIN providers p ON p.id = i.provider_id AND p.deleted_at IS NULL").Where("i.deleted_at IS NULL")
	if owner := middleware.GetOwnerAdminID(c); owner != 0 {
		q = q.Where("p.owner_admin_id = ?", owner)
	}
	if name := strings.TrimSpace(req.Name); name != "" {
		q = q.Where("i.name LIKE ?", "%"+name+"%")
	}
	var total int64
	rows := make([]adminInstanceTrafficRow, 0)
	if err := q.Count(&total).Error; err != nil {
		common.ResponseWithError(c, common.NewError(common.CodeDatabaseError, "无法读取实例流量列表"))
		return
	}
	if err := q.Select(`i.id, i.name, p.name AS provider_name, i.max_traffic AS limit_mb,
		p.enable_traffic_control AS metering_enabled, i.traffic_limited AS instance_limited,
		i.traffic_limit_reason AS instance_limit_reason, p.traffic_limited AS node_limited, p.traffic_reset_day`).
		Order("i.id DESC").Offset((req.Page - 1) * req.PageSize).Limit(req.PageSize).Scan(&rows).Error; err != nil {
		common.ResponseWithError(c, common.NewError(common.CodeDatabaseError, "无法读取实例流量列表"))
		return
	}
	ids := make([]uint, 0, len(rows))
	for _, row := range rows {
		if row.MeteringEnabled {
			ids = append(ids, row.ID)
		}
	}
	stats, err := trafficservice.NewQueryService().BatchGetInstancesCurrentCycleTraffic(ids)
	if err != nil {
		common.ResponseWithError(c, common.NewError(common.CodeDatabaseError, "无法读取当前周期的实例用量"))
		return
	}
	now := time.Now()
	for i := range rows {
		if traffic := stats[rows[i].ID]; traffic != nil {
			rows[i].UsedMB = &traffic.ActualUsageMB
			_, end := trafficservice.CurrentTrafficWindow(rows[i].TrafficResetDay, now)
			rows[i].ResetsAt = &end
		}
	}
	common.ResponseSuccess(c, gin.H{"list": rows, "total": total}, "获取实例流量成功")
}

func setAdminInstanceTrafficQuota(db *gorm.DB, owner, id uint, limitMB int64) error {
	q := db.Model(&provider.Instance{}).Where("id = ? AND provider_id IN (?)", id, trafficProviderScope(db, owner))
	if limitMB > 0 {
		q = q.Where("provider_id IN (?)", trafficProviderScope(db, owner).Where("enable_traffic_control = ?", true))
	}
	res := q.UpdateColumn("max_traffic", limitMB)
	if res.Error != nil || res.RowsAffected != 0 {
		return res.Error
	}
	// MySQL may report zero affected rows when saving the existing value.
	var instance struct {
		ProviderID uint
		LimitMB    int64
	}
	if err := db.Model(&provider.Instance{}).Select("provider_id, max_traffic AS limit_mb").
		Where("id = ? AND provider_id IN (?)", id, trafficProviderScope(db, owner)).Take(&instance).Error; err != nil {
		return err
	}
	if limitMB > 0 {
		var node provider.Provider
		if err := db.Select("enable_traffic_control").Where("id = ? AND id IN (?)", instance.ProviderID, trafficProviderScope(db, owner)).
			Take(&node).Error; err != nil {
			return err
		}
		if !node.EnableTrafficControl {
			return errInstanceMeteringDisabled
		}
	}
	if instance.LimitMB == limitMB {
		return nil
	}
	return errors.New("实例流量配额未更新")
}

// UpdateInstanceTrafficQuota changes this instance's quota, never its node or user quota.
func (api *AdminTrafficAPI) UpdateInstanceTrafficQuota(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		common.ResponseWithError(c, common.NewError(common.CodeValidationError, "无效的实例 ID"))
		return
	}
	var req struct {
		LimitMB *int64 `json:"limitMB"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.LimitMB == nil || *req.LimitMB < 0 || *req.LimitMB > maxInstanceQuotaMiB {
		common.ResponseWithError(c, common.NewError(common.CodeValidationError, "请提供有效的实例流量配额（MiB，0 为取消实例配额）"))
		return
	}
	err = setAdminInstanceTrafficQuota(global.APP_DB.WithContext(c.Request.Context()), middleware.GetOwnerAdminID(c), uint(id), *req.LimitMB)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		common.ResponseWithError(c, common.NewError(common.CodeNotFound, "实例不存在或无权访问"))
	case errors.Is(err, errInstanceMeteringDisabled):
		common.ResponseWithError(c, common.NewError(common.CodeValidationError, err.Error()))
	case err != nil:
		common.ResponseWithError(c, common.NewError(common.CodeDatabaseError, "无法更新实例流量配额"))
	default:
		common.ResponseSuccess(c, gin.H{"id": id, "limitMB": *req.LimitMB}, "实例流量配额已更新")
	}
}
