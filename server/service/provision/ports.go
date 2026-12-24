package provision

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"unicode/utf8"

	"gorm.io/gorm"
	"oneclickvirt/global"
	"oneclickvirt/model/admin"
	"oneclickvirt/model/provider"
	"oneclickvirt/service/resources"
	"oneclickvirt/service/task"
)

var (
	ErrPortQuota     = errors.New("the order has reached its manual port limit")
	ErrPortOperation = errors.New("the node rejected the requested port operation")
	portLocks        [64]sync.Mutex
)

type PortInput struct {
	GuestPort   int    `json:"guestPort"`
	Protocol    string `json:"protocol"`
	Description string `json:"description"`
	IPv6        bool   `json:"ipv6Enabled"`
	Limit       *int   `json:"manualPortLimit"` // policy supplied by the trusted billing module; zero is unlimited
	UDP         bool   `json:"udpEnabled"`
}

type PortView struct {
	ID          uint   `json:"id"`
	HostPort    int    `json:"hostPort"`
	HostPortEnd int    `json:"hostPortEnd"`
	GuestPort   int    `json:"guestPort"`
	PortCount   int    `json:"portCount"`
	Protocol    string `json:"protocol"`
	Description string `json:"description"`
	Status      string `json:"status"`
	Automatic   bool   `json:"isAutomatic"`
	IPv6        bool   `json:"ipv6Enabled"`
	IPv6Address string `json:"ipv6Address"`
}

type PortJob struct {
	PortID uint `json:"portId"`
	TaskID uint `json:"taskId,omitempty"`
}

func (s *Service) portTarget(ctx context.Context, actor Actor, id string) (Instance, error) {
	if actor.BoundProviderID == 0 {
		return Instance{}, ErrNotFound
	}
	return s.readyInstance(ctx, actor, id)
}

// NewDirectPortService does not start task workers to read a port list.
func NewDirectPortService() *Service {
	return &Service{db: global.APP_DB, notify: func() {
		if global.APP_SCHEDULER != nil {
			global.APP_SCHEDULER.TriggerTaskProcessing()
		}
	}}
}

// directPortTarget is only for authenticated administrative integrations
// working with legacy instances. No service token may use a direct ID.
func (s *Service) directPortTarget(ctx context.Context, actor Actor, providerID, instanceID uint, domain string) (Instance, error) {
	if err := s.available(actor); err != nil {
		return Instance{}, err
	}
	if actor.BoundProviderID != 0 || instanceID == 0 {
		return Instance{}, ErrNotFound
	}
	idOnly := providerID == 0 && domain == ""
	if !idOnly && (providerID == 0 || !namePattern.MatchString(domain)) {
		return Instance{}, ErrNotFound
	}
	db := s.db.WithContext(ctx)
	q := db.Select("id", "name", "provider_id").Where("id = ?", instanceID)
	if !idOnly {
		q = q.Where("provider_id = ?", providerID)
	}
	var guest provider.Instance
	err := q.Take(&guest).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Instance{}, ErrNotFound
	}
	if err != nil {
		return Instance{}, err
	}
	if guest.ProviderID == 0 || (!idOnly && guest.Name != domain) {
		return Instance{}, ErrNotFound
	}
	if err := verifyProvider(db, actor, guest.ProviderID, false); err != nil {
		return Instance{}, err
	}
	return Instance{ID: guest.ID, Name: guest.Name, ProviderID: guest.ProviderID}, nil
}

func (s *Service) GetInstancePorts(ctx context.Context, actor Actor, providerID, instanceID uint, domain string) ([]PortView, error) {
	vm, err := s.directPortTarget(ctx, actor, providerID, instanceID, domain)
	if err != nil {
		return nil, err
	}
	return s.getPorts(ctx, vm)
}

func (s *Service) CreateInstancePort(ctx context.Context, actor Actor, providerID, instanceID uint, domain string, in PortInput) (PortJob, error) {
	if !validatePortInput(in) {
		return PortJob{}, ErrInvalid
	}
	vm, err := s.directPortTarget(ctx, actor, providerID, instanceID, domain)
	if err != nil {
		return PortJob{}, err
	}
	return s.createPort(ctx, actor, vm, in)
}

func (s *Service) DeleteInstancePort(ctx context.Context, actor Actor, providerID, instanceID uint, domain string, portID uint) (PortJob, error) {
	vm, err := s.directPortTarget(ctx, actor, providerID, instanceID, domain)
	if err != nil {
		return PortJob{}, err
	}
	return s.deletePort(ctx, actor, vm, portID)
}

func (s *Service) portRows(ctx context.Context, vm Instance) (ports []provider.Port, err error) {
	err = s.db.WithContext(ctx).Where("instance_id = ? AND provider_id = ?", vm.ID, vm.ProviderID).Order("id").Find(&ports).Error
	return
}

func (s *Service) GetPorts(ctx context.Context, actor Actor, id string) ([]PortView, error) {
	vm, err := s.portTarget(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	return s.getPorts(ctx, vm)
}

func (s *Service) getPorts(ctx context.Context, vm Instance) ([]PortView, error) {
	ports, err := s.portRows(ctx, vm)
	if err != nil {
		return nil, err
	}
	out := make([]PortView, 0, len(ports))
	for _, p := range ports {
		out = append(out, PortView{p.ID, p.HostPort, p.HostPortEnd, p.GuestPort, p.PortCount, p.Protocol, p.Description, p.Status,
			p.IsAutomatic || (p.PortType != "manual" && p.PortType != "batch"), p.IPv6Enabled, p.IPv6Address})
	}
	return out, nil
}

func validatePortInput(in PortInput) bool {
	return in.GuestPort >= 1 && in.GuestPort <= 65535 && utf8.RuneCountInString(in.Description) <= 100 &&
		(in.Protocol == "tcp" || in.UDP && (in.Protocol == "udp" || in.Protocol == "both")) &&
		(in.Limit == nil || *in.Limit >= 0 && *in.Limit <= 65535)
}

func (s *Service) CreatePort(ctx context.Context, actor Actor, id string, in PortInput) (PortJob, error) {
	if !validatePortInput(in) {
		return PortJob{}, ErrInvalid
	}
	vm, err := s.portTarget(ctx, actor, id)
	if err != nil {
		return PortJob{}, err
	}
	return s.createPort(ctx, actor, vm, in)
}

func (s *Service) createPort(ctx context.Context, actor Actor, vm Instance, in PortInput) (PortJob, error) {
	lk := &portLocks[vm.ID%uint(len(portLocks))]
	lk.Lock()
	defer lk.Unlock()
	limit := 5
	if in.Limit != nil {
		limit = *in.Limit
	}
	if in.IPv6 {
		var node provider.Provider
		if err := s.db.WithContext(ctx).Select("network_type").First(&node, vm.ProviderID).Error; err != nil {
			return PortJob{}, err
		}
		var guest provider.Instance
		if err := s.db.WithContext(ctx).Select("network_type").Where("id = ? AND provider_id = ?", vm.ID, vm.ProviderID).Take(&guest).Error; err != nil {
			return PortJob{}, err
		}
		if node.NetworkType != "nat_ipv4_ipv6" || guest.NetworkType != "nat_ipv4_ipv6" {
			return PortJob{}, ErrPortOperation
		}
	}
	portID, data, err := new(resources.PortMappingService).CreateBillingPortMappingWithTask(admin.CreatePortMappingRequest{
		InstanceID: vm.ID, GuestPort: in.GuestPort, PortCount: 1, Protocol: in.Protocol, Description: in.Description, IPv6Enabled: &in.IPv6,
	}, limit)
	if errors.Is(err, resources.ErrBillingPortQuota) {
		return PortJob{}, ErrPortQuota
	}
	if err != nil {
		return PortJob{}, ErrPortOperation
	}
	if data == nil {
		return PortJob{PortID: portID}, nil
	}
	out, err := s.queuePort(actor, vm, portID, "create-port-mapping", data)
	if err != nil {
		_ = s.db.Unscoped().Where("instance_id = ? AND provider_id = ? AND status = ?", vm.ID, vm.ProviderID, "pending").Delete(&provider.Port{}, portID).Error
	}
	return out, err
}

func (s *Service) DeletePort(ctx context.Context, actor Actor, id string, portID uint) (PortJob, error) {
	vm, err := s.portTarget(ctx, actor, id)
	if err != nil {
		return PortJob{}, err
	}
	return s.deletePort(ctx, actor, vm, portID)
}

func (s *Service) deletePort(ctx context.Context, actor Actor, vm Instance, portID uint) (PortJob, error) {
	lk := &portLocks[vm.ID%uint(len(portLocks))]
	lk.Lock()
	defer lk.Unlock()
	var p provider.Port
	err := s.db.WithContext(ctx).Where("id = ? AND instance_id = ? AND provider_id = ?", portID, vm.ID, vm.ProviderID).Take(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return PortJob{}, ErrNotFound
	}
	if err != nil {
		return PortJob{}, err
	}
	if p.IsAutomatic || (p.PortType != "manual" && p.PortType != "batch") || p.Status == "pending" || p.Status == "deleting" {
		return PortJob{}, ErrPortOperation
	}
	data, err := new(resources.PortMappingService).DeletePortMappingWithTask(p.ID)
	if err != nil {
		return PortJob{}, ErrPortOperation
	}
	out, err := s.queuePort(actor, vm, p.ID, "delete-port-mapping", data)
	if err != nil {
		_ = s.db.Model(&p).Where("status = ?", "deleting").Update("status", p.Status).Error
	}
	return out, err
}

func (s *Service) queuePort(actor Actor, vm Instance, portID uint, kind string, data any) (PortJob, error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return PortJob{}, ErrQueue
	}
	job, err := task.GetTaskService().CreateTask(actor.OperatorID, &vm.ProviderID, &vm.ID, kind, string(raw), 600)
	if err != nil {
		return PortJob{}, ErrQueue
	}
	if s.notify != nil {
		s.notify()
	}
	return PortJob{PortID: portID, TaskID: job.ID}, nil
}
