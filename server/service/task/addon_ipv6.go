package task

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"oneclickvirt/global"
	adminModel "oneclickvirt/model/admin"
	providerModel "oneclickvirt/model/provider"
	providerCore "oneclickvirt/provider"
	ipv6pool "oneclickvirt/service/ipv6pool"
	runtime "oneclickvirt/service/provider"
	"oneclickvirt/service/taskgate"
	"oneclickvirt/utils"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const IndependentIPv6Task = "attach-independent-ipv6"

var (
	ErrIPv6Target      = errors.New("目标实例或节点不存在")
	ErrIPv6Busy        = errors.New("实例未运行或已有任务正在进行")
	ErrIPv6Unavailable = errors.New("此实例不支持申请独立 IPv6，或节点没有可用的原生 IPv6 地址")
)

type IndependentIPv6Request struct {
	ProviderID uint   `json:"providerId"`
	InstanceID uint   `json:"instanceId"`
	Domain     string `json:"domain"`
	OwnerID    uint   `json:"providerOwnerId"`
}

func SupportsIndependentIPv6Network(node providerModel.Provider, vm providerModel.Instance) bool {
	if vm.InstanceType != "container" || (node.Type != "lxd" && node.Type != "incus") {
		return false
	}
	return IPv4OnlyIndependentIPv6Network(vm) || vm.NetworkType == "nat_ipv4_ipv6"
}

func IPv4OnlyIndependentIPv6Network(vm providerModel.Instance) bool {
	return vm.NetworkType == "nat_ipv4" || vm.NetworkType == "dedicated_ipv4"
}

// Do not replace a guest's own public address. A public NAT frontend with a
// private (or absent) guest address is not a native address assigned to it.
func InstanceHasPublicGuestIPv6(vm providerModel.Instance) bool {
	ip, err := utils.NormalizeIPv6Address(vm.IPv6Address)
	return err == nil && utils.IsPublicIPv6(ip)
}

// Configured traffic quotas do not gate address allocation. Keep the guard for
// active enforcement and egress policy; the separate NIC is not accounted for
// by the existing IPv4-only monitor.
func SupportsIndependentIPv6(node providerModel.Provider, vm providerModel.Instance) bool {
	return SupportsIndependentIPv6Network(node, vm) && vm.EgressProfileID == "" &&
		!node.TrafficLimited && !vm.TrafficLimited
}

func independentIPv6Target(db *gorm.DB, in IndependentIPv6Request, lock bool) (providerModel.Provider, providerModel.Instance, error) {
	var vm providerModel.Instance
	var node providerModel.Provider
	q := db.Where("id = ? AND provider_id = ?", in.InstanceID, in.ProviderID)
	if lock {
		q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	if err := q.Take(&vm).Error; err != nil {
		return node, vm, err
	}
	if vm.Name != in.Domain {
		return node, vm, ErrIPv6Target
	}
	q = db.Select("id", "type", "owner_admin_id", "traffic_limited").Where("id = ?", in.ProviderID)
	if in.OwnerID != 0 {
		q = q.Where("owner_admin_id = ?", in.OwnerID)
	}
	if err := q.Take(&node).Error; err != nil {
		return node, vm, err
	}
	return node, vm, nil
}

func QueueIndependentIPv6(ctx context.Context, db *gorm.DB, in IndependentIPv6Request) (job adminModel.Task, created bool, err error) {
	var isolation []*sql.TxOptions
	if db.Dialector.Name() == "mysql" {
		isolation = append(isolation, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	}
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := taskgate.EnsureAcceptingInTx(tx); err != nil {
			return err
		}
		node, vm, err := independentIPv6Target(tx, in, true)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrIPv6Target
		}
		if err != nil {
			return err
		}
		if !SupportsIndependentIPv6(node, vm) {
			return ErrIPv6Unavailable
		}
		binding, err := ipv6pool.IPv6Binding(tx, node.ID, vm.ID)
		if err != nil {
			return err
		}
		if binding.IndependentState == ipv6pool.IndependentIPv6Ready || InstanceHasPublicGuestIPv6(vm) {
			job.Status = mainTaskStatusCompleted
			return nil
		}
		if vm.Status != "running" {
			return ErrIPv6Busy
		}
		if binding.ID != 0 && (binding.TunnelID != nil || binding.Source == ipv6pool.SourceTunnel ||
			(binding.IndependentState == "" && !IPv4OnlyIndependentIPv6Network(vm))) {
			return ErrIPv6Unavailable
		}
		err = tx.Where("instance_id = ? AND status IN ?", vm.ID, []string{
			mainTaskStatusPending, mainTaskStatusProcessing, mainTaskStatusRunning, mainTaskStatusCancelling,
		}).Order("id ASC").Take(&job).Error
		if err == nil {
			var queued IndependentIPv6Request
			if job.TaskType == IndependentIPv6Task && json.Unmarshal([]byte(job.TaskData), &queued) == nil &&
				queued.ProviderID == in.ProviderID && queued.InstanceID == in.InstanceID && queued.Domain == in.Domain {
				return nil
			}
			return ErrIPv6Busy
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		hasPool, err := ipv6pool.NativeIPv6Available(tx, node.ID, vm.ID)
		if err != nil {
			return err
		}
		if !hasPool {
			return ErrIPv6Unavailable
		}
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		job = adminModel.Task{UserID: vm.UserID, ProviderID: &vm.ProviderID, InstanceID: &vm.ID,
			TaskType: IndependentIPv6Task, Status: mainTaskStatusPending, TaskData: string(data),
			TimeoutDuration: 180, EstimatedDuration: 30}
		if err := reserveInstanceOperationInTx(tx, &job); err != nil {
			return ErrIPv6Busy
		}
		if err := tx.Create(&job).Error; err != nil {
			return err
		}
		// As with destructive admin lifecycle work, don't force-cancel
		// an in-flight SSH device mutation. Pending admins can still cancel.
		if err := tx.Model(&job).UpdateColumn("is_force_stoppable", false).Error; err != nil {
			return err
		}
		job.IsForceStoppable = false
		created = true
		return nil
	}, isolation...)
	return job, created && err == nil, err
}

type attachIndependentIPv6 func(context.Context, uint, string, string) error

func executeIndependentIPv6(ctx context.Context, db *gorm.DB, job *adminModel.Task, attach attachIndependentIPv6) error {
	var in IndependentIPv6Request
	if job.ProviderID == nil || job.InstanceID == nil || json.Unmarshal([]byte(job.TaskData), &in) != nil ||
		*job.ProviderID != in.ProviderID || *job.InstanceID != in.InstanceID {
		return ErrIPv6Target
	}
	node, vm, err := independentIPv6Target(db.WithContext(ctx), in, false)
	if err != nil || vm.UserID != job.UserID {
		return ErrIPv6Target
	}
	if !SupportsIndependentIPv6(node, vm) {
		return ErrIPv6Unavailable
	}
	if vm.Status != "running" {
		return ErrIPv6Busy
	}
	binding, err := ipv6pool.IPv6Binding(db.WithContext(ctx), node.ID, vm.ID)
	if err != nil {
		return err
	}
	if binding.IndependentState == ipv6pool.IndependentIPv6Ready || InstanceHasPublicGuestIPv6(vm) {
		return nil
	}

	if providerInstanceIdentifier(vm) != vm.Name {
		return ErrIPv6Target
	}
	address, err := ipv6pool.NewServiceWithDB(db).ReserveIndependentIPv6(ctx, node.ID, vm.ID, IPv4OnlyIndependentIPv6Network(vm))
	if err != nil {
		return ErrIPv6Unavailable
	}
	if !utils.IsPublicIPv6(address) {
		return ErrIPv6Unavailable
	}
	// Keep the binding on any error, including timeout or a failed write-back.
	// A retry resolves the same /128 and reconciles the same device.
	if err := attach(ctx, node.ID, vm.Name, address); err != nil {
		return err
	}
	persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	err = db.WithContext(persist).Transaction(func(tx *gorm.DB) error {
		var current providerModel.Instance
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND provider_id = ? AND name = ? AND status = ?", vm.ID, node.ID, vm.Name, "running").
			Take(&current).Error; err != nil {
			return err
		}
		if current.NetworkType != vm.NetworkType || (InstanceHasPublicGuestIPv6(current) && current.IPv6Address != address) {
			return ErrIPv6Target
		}
		res := tx.Model(&providerModel.ProviderIPv6Pool{}).
			Where("provider_id = ? AND instance_id = ? AND address = ? AND is_allocated = ? AND deleted_at IS NULL AND independent_state = ?",
				node.ID, vm.ID, address, true, ipv6pool.IndependentIPv6Reserved).
			Update("independent_state", ipv6pool.IndependentIPv6Ready)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return ErrIPv6Target
		}
		// Preserve the older IPv4-only display when there is no existing IPv6
		// to overwrite. Never change a dual-stack NAT frontend or guest ULA.
		if IPv4OnlyIndependentIPv6Network(current) && current.IPv6Address == "" && current.PublicIPv6 == "" {
			return tx.Model(&current).Updates(map[string]interface{}{"public_ipv6": address, "ipv6_address": address}).Error
		}
		return nil
	})
	if err != nil {
		return errors.New("节点已确认独立 IPv6，但未能保存实例记录；地址已保留，请重试")
	}
	return nil
}

func (s *TaskService) runIndependentIPv6(ctx context.Context, job *adminModel.Task) error {
	return executeIndependentIPv6(ctx, global.APP_DB, job, func(ctx context.Context, node uint, guest, address string) error {
		p, err := runtime.EnsureProviderConnected(ctx, node)
		if err != nil {
			return errors.New("无法连接实例节点")
		}
		cap, ok := p.(providerCore.IndependentIPv6Provider)
		if !ok {
			return ErrIPv6Unavailable
		}
		return cap.AttachIndependentIPv6(ctx, guest, strings.TrimSpace(address))
	})
}
