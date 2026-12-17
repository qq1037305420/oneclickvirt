package provision

import (
	"context"
	"errors"

	"oneclickvirt/constant"
	"oneclickvirt/model/admin"
	providerModel "oneclickvirt/model/provider"
	"oneclickvirt/service/admin/instance"
	"oneclickvirt/service/task"
)

var ErrTrafficLocked = errors.New("instance is over quota or restricted by traffic policy")

func (s *Service) Power(ctx context.Context, actor Actor, id, action string) (uint, error) {
	if action != "start" && action != "restart" {
		return 0, ErrInvalid
	}
	ref, err := s.readyInstance(ctx, actor, id)
	if err != nil {
		return 0, err
	}
	return s.powerInstance(ctx, actor, ref, action)
}

func (s *Service) powerInstance(ctx context.Context, actor Actor, ref Instance, action string) (uint, error) {
	state, err := s.getInstanceTraffic(ctx, ref)
	if err != nil {
		return 0, err
	}
	if state.Limited || state.OverQuota {
		return 0, ErrTrafficLocked
	}
	if action == "start" && ref.Status == "running" {
		return 0, nil
	}
	job, err := instance.NewService(task.GetTaskService()).InstanceActionWithTask(ref.ID, admin.InstanceActionRequest{Action: action}, actor.ProviderOwnerID)
	if err != nil {
		return 0, ErrInstanceNotReady
	}
	return job, nil
}

func (s *Service) Delete(ctx context.Context, actor Actor, id string) (bool, error) {
	result, err := s.Get(ctx, actor, id)
	if err != nil {
		return false, err
	}
	if result.Status != "succeeded" || result.InstanceID == nil {
		return false, ErrInstanceNotReady
	}
	if result.Instance == nil {
		return false, nil
	}
	if err := instance.NewService(task.GetTaskService()).DeleteInstance(*result.InstanceID, actor.ProviderOwnerID); err != nil {
		return false, ErrInstanceNotReady
	}
	return true, nil
}

type Resources struct {
	CPU    *int   `json:"cpu,omitempty"`
	Memory *int64 `json:"memory,omitempty"` // MiB
	Disk   *int64 `json:"disk,omitempty"`   // MiB
}

func (s *Service) Resize(ctx context.Context, actor Actor, id string, input Resources) error {
	req, err := makeInstanceResizeRequest(input)
	if err != nil {
		return err
	}
	ref, err := s.readyInstance(ctx, actor, id)
	if err != nil {
		return err
	}
	return resizeInstance(actor, ref, req)
}

func makeInstanceResizeRequest(input Resources) (admin.UpdateInstanceRequest, error) {
	req := admin.UpdateInstanceRequest{ProvidedFields: map[string]bool{}}
	if input.CPU != nil {
		if *input.CPU < 1 || *input.CPU > 4096 {
			return admin.UpdateInstanceRequest{}, ErrInvalid
		}
		req.CPU = *input.CPU
		req.ProvidedFields["cpu"] = true
	}
	if input.Memory != nil {
		if *input.Memory < 1 || *input.Memory > 16777216 {
			return admin.UpdateInstanceRequest{}, ErrInvalid
		}
		req.Memory = *input.Memory
		req.ProvidedFields["memory"] = true
	}
	if input.Disk != nil {
		if *input.Disk < 1 || *input.Disk > 1<<30 {
			return admin.UpdateInstanceRequest{}, ErrInvalid
		}
		req.Disk = *input.Disk
		req.ProvidedFields["disk"] = true
	}
	if len(req.ProvidedFields) == 0 {
		return admin.UpdateInstanceRequest{}, ErrInvalid
	}
	return req, nil
}

func resizeInstance(actor Actor, ref Instance, req admin.UpdateInstanceRequest) error {
	req.ID = ref.ID
	if err := instance.NewService(task.GetTaskService()).UpdateInstance(req, actor.ProviderOwnerID); err != nil {
		return ErrInstanceNotReady
	}
	return nil
}

type GuestAccess struct {
	Password string `json:"password"`
}

// GuestPassword is not part of the public order status. The dedicated,
// node-bound billing token may fetch the guest credential for that exact
// order, without having access to SSH keys or the provider's credentials.
func (s *Service) GuestPassword(ctx context.Context, actor Actor, id string) (GuestAccess, error) {
	if actor.BoundProviderID == 0 {
		return GuestAccess{}, ErrNotFound
	}
	ref, err := s.readyInstance(ctx, actor, id)
	if err != nil {
		return GuestAccess{}, err
	}
	if !constant.IsDetailAvailableStatus(ref.Status) {
		return GuestAccess{}, ErrInstanceNotReady
	}
	var vm providerModel.Instance
	err = s.db.WithContext(ctx).Select("password").Where("id = ? AND provider_id = ? AND status = ?",
		ref.ID, actor.BoundProviderID, ref.Status).Take(&vm).Error
	if err != nil {
		return GuestAccess{}, ErrInstanceNotReady
	}
	return GuestAccess{Password: vm.Password}, nil
}
