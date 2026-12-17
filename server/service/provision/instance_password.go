package provision

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"oneclickvirt/constant"
	"oneclickvirt/model/admin"
	"oneclickvirt/model/provider"
	"oneclickvirt/service/task"
)

func (s *Service) ResetInstancePassword(ctx context.Context, actor Actor, node, id uint, domain, password string) (PasswordReset, error) {
	if !task.ValidBillingPassword(password) {
		return PasswordReset{}, fmt.Errorf("%w: password must be 8–64 letters, digits or !@#%%^*_.+=?~-", ErrInvalid)
	}
	vm, err := s.directPortTarget(ctx, actor, node, id, domain)
	if err != nil {
		return PasswordReset{}, err
	}
	queue := s.queuePassword
	if queue == nil {
		queue = task.GetTaskService().QueueBillingPassword
	}
	request := task.BillingPasswordTask{
		ResetPasswordTaskRequest: admin.ResetPasswordTaskRequest{InstanceId: vm.ID, ProviderId: vm.ProviderID},
		DirectOperatorID:         actor.OperatorID,
	}
	job, created, err := queue(ctx, s.db, request, password)
	if errors.Is(err, task.ErrBillingPasswordBusy) {
		return PasswordReset{}, ErrPasswordResetBusy
	}
	if err != nil {
		return PasswordReset{}, ErrQueue
	}
	if created && s.notify != nil {
		s.notify()
	}
	return passwordResetResult(job), nil
}

func (s *Service) GetInstancePasswordReset(ctx context.Context, actor Actor, node, id uint, domain string, taskID uint) (PasswordReset, error) {
	if taskID == 0 {
		return PasswordReset{}, ErrNotFound
	}
	vm, err := s.directPortTarget(ctx, actor, node, id, domain)
	if err != nil {
		return PasswordReset{}, err
	}
	var job admin.Task
	err = s.db.WithContext(ctx).Select("id", "status", "task_data").
		Where("id = ? AND instance_id = ? AND provider_id = ? AND task_type = ?", taskID, vm.ID, vm.ProviderID, "reset-password").Take(&job).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return PasswordReset{}, ErrNotFound
	}
	if err != nil {
		return PasswordReset{}, err
	}
	var req task.BillingPasswordTask
	if json.Unmarshal([]byte(job.TaskData), &req) != nil || req.DirectOperatorID != actor.OperatorID ||
		req.ProvisionID != "" || req.ProviderId != vm.ProviderID || req.InstanceId != vm.ID {
		return PasswordReset{}, ErrNotFound
	}
	return passwordResetResult(job), nil
}

func (s *Service) InstanceGuestPassword(ctx context.Context, actor Actor, node, id uint, domain string) (GuestAccess, error) {
	ref, err := s.directPortTarget(ctx, actor, node, id, domain)
	if err != nil {
		return GuestAccess{}, err
	}
	var vm provider.Instance
	err = s.db.WithContext(ctx).Select("name", "status", "password").
		Where("id = ? AND provider_id = ?", ref.ID, ref.ProviderID).Take(&vm).Error
	if err != nil || vm.Name != domain || !constant.IsDetailAvailableStatus(vm.Status) {
		return GuestAccess{}, ErrInstanceNotReady
	}
	return GuestAccess{Password: vm.Password}, nil
}
