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
	Address   string `json:"address"`
	CanApply  bool   `json:"canApply"`
	ShowPanel bool   `json:"showPanel"`
	Status    string `json:"status"`
	Message   string `json:"message"`
	TaskID    uint   `json:"taskId,omitempty"`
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
	binding, err := ipv6pool.IPv6Binding(db, node, id)
	if err != nil {
		return IndependentIPv6{}, err
	}
	if binding.IndependentState == ipv6pool.IndependentIPv6Ready && utils.IsPublicIPv6(binding.Address) {
		return IndependentIPv6{Address: binding.Address, ShowPanel: true, Status: "assigned", Message: "已分配独立 IPv6"}, nil
	}
	if address := independentAddress(guest); address != "" {
		return IndependentIPv6{Address: address, ShowPanel: true, Status: "assigned", Message: "已分配独立 IPv6"}, nil
	}
	var providerNode provider.Provider
	if err = db.Select("id", "type", "network_type", "traffic_limited").First(&providerNode, node).Error; err != nil {
		return IndependentIPv6{}, err
	}
	if !task.SupportsIndependentIPv6Network(providerNode, guest) || task.InstanceHasPublicGuestIPv6(guest) {
		return IndependentIPv6{Status: "unsupported", Message: "此实例网络不支持在线申请独立 IPv6"}, nil
	}
	configured, err := ipv6pool.NativeIPv6Configured(db, node)
	if err != nil {
		return IndependentIPv6{}, err
	}
	if !configured && binding.IndependentState != ipv6pool.IndependentIPv6Reserved {
		// A legacy dual-stack node/guest still gets a status page, but a
		// genuinely IPv4-only node must not advertise an empty IPv6 tab.
		showPanel := utils.NetworkTypeHasIPv6(providerNode.NetworkType) || guest.NetworkType == "nat_ipv4_ipv6"
		return IndependentIPv6{ShowPanel: showPanel, Status: "unavailable", Message: "节点尚未配置原生 IPv6 地址池"}, nil
	}
	if binding.ID != 0 && (binding.TunnelID != nil || binding.Source == ipv6pool.SourceTunnel ||
		(binding.IndependentState == "" && !task.IPv4OnlyIndependentIPv6Network(guest))) {
		return IndependentIPv6{ShowPanel: true, Status: "unsupported", Message: "实例已有其他 IPv6 地址绑定，不能覆盖"}, nil
	}
	if !task.SupportsIndependentIPv6(providerNode, guest) {
		return IndependentIPv6{ShowPanel: true, Status: "unsupported", Message: "此节点或实例正处于流量限制状态，或实例配置了出站策略，暂不能申请独立 IPv6"}, nil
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
		return IndependentIPv6{ShowPanel: true, Status: "unavailable", Message: "启动容器后才能申请独立 IPv6"}, nil
	}
	available, err := ipv6pool.NativeIPv6Available(db, node, id)
	if err != nil {
		return IndependentIPv6{}, err
	}
	if !available {
		return IndependentIPv6{ShowPanel: true, Status: "unavailable", Message: "节点的原生 IPv6 地址池没有可用地址"}, nil
	}
	if job.Status == "failed" || job.Status == "timeout" || job.Status == "cancelled" {
		return IndependentIPv6{ShowPanel: true, CanApply: true, Status: "failed", Message: "上次申请未完成，请在管理面板查看任务后重试", TaskID: job.ID}, nil
	}
	return IndependentIPv6{ShowPanel: true, CanApply: true, Status: "unassigned", Message: "尚未分配独立 IPv6"}, nil
}

func independentIPv6Pending(job admin.Task) IndependentIPv6 {
	if job.Status == "pending" || job.Status == "processing" {
		return IndependentIPv6{ShowPanel: true, TaskID: job.ID, Status: "queued", Message: "独立 IPv6 申请已排队"}
	}
	return IndependentIPv6{ShowPanel: true, TaskID: job.ID, Status: "running", Message: "正在配置独立 IPv6"}
}

func (s *Service) ApplyInstanceIPv6(ctx context.Context, actor Actor, node, id uint, domain string) (IndependentIPv6, error) {
	current, err := s.InstanceIPv6(ctx, actor, node, id, domain)
	if err != nil || current.Status == "assigned" || current.Status == "queued" || current.Status == "running" {
		return current, err
	}
	if !current.CanApply {
		return current, task.ErrIPv6Unavailable
	}
	job, created, err := task.QueueIndependentIPv6(ctx, s.db, task.IndependentIPv6Request{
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
