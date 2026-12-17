package provision

import (
	"context"
	"errors"
	"fmt"
	"time"

	"oneclickvirt/model/admin"
	providerModel "oneclickvirt/model/provider"
	"oneclickvirt/service/admin/instance"
	"oneclickvirt/service/task"

	"gorm.io/gorm"
)

// InstancePower operates on the exact administratively authorized instance ID
// even when the original creation request isn't recorded in Provision.
func (s *Service) InstancePower(ctx context.Context, actor Actor, providerID, instanceID uint, domain, action string) (uint, error) {
	if action != "start" && action != "stop" && action != "restart" {
		return 0, ErrInvalid
	}
	ref, err := s.directPortTarget(ctx, actor, providerID, instanceID, domain)
	if err != nil {
		return 0, err
	}
	var guest providerModel.Instance
	err = s.db.WithContext(ctx).Select("status", "expires_at", "is_frozen").Where("id = ? AND provider_id = ? AND name = ?", ref.ID, ref.ProviderID, ref.Name).Take(&guest).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	ref.Status = guest.Status
	if action != "stop" {
		if guest.IsFrozen || (guest.ExpiresAt != nil && !guest.ExpiresAt.After(time.Now())) {
			return 0, ErrInstanceNotReady
		}
		return s.powerInstance(ctx, actor, ref, action)
	}
	if ref.Status == "stopped" {
		stopped, err := s.keepInstanceStopped(ctx, ref)
		if err != nil {
			return 0, err
		}
		if !stopped {
			return 0, ErrInstanceNotReady
		}
		return 0, nil
	}
	job, err := instance.NewService(task.GetTaskService()).InstanceActionWithTask(ref.ID,
		admin.InstanceActionRequest{Action: "stop"}, actor.ProviderOwnerID)
	if err != nil {
		return 0, ErrInstanceNotReady
	}
	return job, nil
}

func (s *Service) DeleteInstance(ctx context.Context, actor Actor, providerID, instanceID uint, domain string) error {
	ref, err := s.directPortTarget(ctx, actor, providerID, instanceID, domain)
	if err != nil {
		return err
	}
	if err := instance.NewService(task.GetTaskService()).DeleteInstance(ref.ID, actor.ProviderOwnerID); err != nil {
		return ErrInstanceNotReady
	}
	return nil
}

func (s *Service) ResizeInstance(ctx context.Context, actor Actor, providerID, instanceID uint, domain string, input Resources) error {
	req, err := makeInstanceResizeRequest(input)
	if err != nil {
		return err
	}
	ref, err := s.directPortTarget(ctx, actor, providerID, instanceID, domain)
	if err != nil {
		return err
	}
	return resizeInstance(actor, ref, req)
}

func (s *Service) GetInstanceTraffic(ctx context.Context, actor Actor, providerID, instanceID uint, domain string) (Traffic, error) {
	ref, err := s.directPortTarget(ctx, actor, providerID, instanceID, domain)
	if err != nil {
		return Traffic{}, err
	}
	return s.getInstanceTraffic(ctx, ref)
}

func (s *Service) SetInstanceTrafficLimit(ctx context.Context, actor Actor, providerID, instanceID uint, domain string, mb int64) error {
	if !validTrafficLimit(mb) {
		return fmt.Errorf("%w: trafficLimitMB out of range", ErrInvalid)
	}
	ref, err := s.directPortTarget(ctx, actor, providerID, instanceID, domain)
	if err != nil {
		return err
	}
	return s.setInstanceTrafficLimit(ctx, actor, ref, mb)
}
