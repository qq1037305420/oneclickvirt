package provision

import (
	"context"
	"errors"
	"net/netip"
	"strings"

	"oneclickvirt/model/admin"
	"oneclickvirt/model/provider"
	"oneclickvirt/service/ipv6pool"
	"oneclickvirt/service/task"
	"oneclickvirt/utils"

	"gorm.io/gorm"
)

type IndependentIPv6 struct {
	Address  string `json:"address"`
	CanApply bool   `json:"canApply"`
	Status   string `json:"status"`
	Message  string `json:"message"`
	TaskID   uint   `json:"taskId,omitempty"`
}

func independentAddress(vm provider.Instance) string {
	// A PublicIPv6 field can describe the frontend of NAT mappings, not a
	// public address held by the guest. Show only an in-guest public address.
	ip, err := utils.NormalizeIPv6Address(vm.IPv6Address)
	if err != nil || !utils.IsPublicIPv6(ip) {
		return ""
	}
	if strings.TrimSpace(vm.PublicIPv6) != "" {
		raw, e := utils.NormalizeIPv6Address(vm.PublicIPv6)
		if e != nil {
			return ""
		}
		p, e := netip.ParseAddr(raw)
		if e != nil || p.String() != ip {
			return ""
		}
	}
	return ip
}

func (s *Service) InstanceIPv6(ctx context.Context, actor Actor, node, id uint, domain string) (IndependentIPv6, error) {
	vm, err := s.directPortTarget(ctx, actor, node, id, domain)
	if err != nil {
		return IndependentIPv6{}, err
	}
	db := s.db.WithContext(ctx)
	var guest provider.Instance
	if err = db.Where("id = ? AND provider_id = ?", vm.ID, vm.ProviderID).Take(&guest).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			err = ErrNotFound
		}
		return IndependentIPv6{}, err
	}
	if guest.Name != domain {
		return IndependentIPv6{}, ErrNotFound
	}
	if address := independentAddress(guest); address != "" {
		return IndependentIPv6{Address: address, Status: "assigned", Message: "已分配独立 IPv6"}, nil
	}
	var providerNode provider.Provider
	if err = db.Select("id", "type", "enable_traffic_control", "traffic_limited").First(&providerNode, node).Error; err != nil {
		return IndependentIPv6{}, err
	}
	if !task.SupportsIndependentIPv6Network(providerNode, guest) || guest.PublicIPv6 != "" || guest.IPv6Address != "" {
		return IndependentIPv6{Status: "unsupported", Message: "此实例网络不支持在线申请独立 IPv6"}, nil
	}
	if !task.SupportsIndependentIPv6(providerNode, guest) {
		return IndependentIPv6{Status: "unsupported", Message: "此节点或实例启用了流量控制或出站策略，暂不支持在线申请独立 IPv6"}, nil
	}
	var job admin.Task
	err = db.Where("instance_id = ? AND provider_id = ? AND task_type = ?", id, node, task.IndependentIPv6Task).
		Order("id DESC").Take(&job).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return IndependentIPv6{}, err
	}
	switch job.Status {
	case "pending", "processing", "running", "cancelling":
		return independentIPv6Pending(job), nil
	}
	if guest.Status != "running" {
		return IndependentIPv6{Status: "unavailable", Message: "启动容器后才能申请独立 IPv6"}, nil
	}
	available, err := ipv6pool.NativeIPv6Available(db, node, id)
	if err != nil {
		return IndependentIPv6{}, err
	}
	if !available {
		return IndependentIPv6{Status: "unavailable", Message: "节点尚无可用的原生 IPv6 地址池"}, nil
	}
	if job.Status == "failed" || job.Status == "timeout" || job.Status == "cancelled" {
		return IndependentIPv6{CanApply: true, Status: "failed", Message: "上次申请未完成，请在管理面板查看任务后重试", TaskID: job.ID}, nil
	}
	return IndependentIPv6{CanApply: true, Status: "unassigned", Message: "尚未分配独立 IPv6"}, nil
}

func independentIPv6Pending(job admin.Task) IndependentIPv6 {
	if job.Status == "pending" || job.Status == "processing" {
		return IndependentIPv6{TaskID: job.ID, Status: "queued", Message: "独立 IPv6 申请已排队"}
	}
	return IndependentIPv6{TaskID: job.ID, Status: "running", Message: "正在配置独立 IPv6"}
}

func (s *Service) ApplyInstanceIPv6(ctx context.Context, actor Actor, node, id uint, domain string) (IndependentIPv6, error) {
	current, err := s.InstanceIPv6(ctx, actor, node, id, domain)
	if err != nil || current.Status == "assigned" || current.Status == "queued" || current.Status == "running" {
		return current, err
	}
	if !current.CanApply {
		return current, task.ErrIPv6Unavailable
	}
	job, created, err := task.GetTaskService().QueueIndependentIPv6(ctx, s.db, task.IndependentIPv6Request{
		ProviderID: node, InstanceID: id, Domain: domain, OwnerID: actor.ProviderOwnerID,
	})
	switch {
	case errors.Is(err, task.ErrIPv6Target):
		return IndependentIPv6{}, ErrNotFound
	case errors.Is(err, task.ErrIPv6Unavailable), errors.Is(err, task.ErrIPv6Busy):
		return IndependentIPv6{}, err
	case err != nil:
		return IndependentIPv6{}, ErrQueue
	}
	if created && s.notify != nil {
		s.notify()
	}
	if job.Status == "completed" {
		return s.InstanceIPv6(ctx, actor, node, id, domain)
	}
	return independentIPv6Pending(job), nil
}
