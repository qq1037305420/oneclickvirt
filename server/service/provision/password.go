package provision

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"oneclickvirt/model/admin"
	"oneclickvirt/service/task"

	"gorm.io/gorm"
)

var ErrPasswordResetBusy = errors.New("the instance must be running with no other operation pending")

type PasswordReset struct {
	TaskID uint   `json:"taskId,omitempty"`
	Status string `json:"status"`
}

func (s *Service) ResetPassword(ctx context.Context, actor Actor, id string, password string) (PasswordReset, error) {
	if actor.BoundProviderID == 0 {
		return PasswordReset{}, ErrNotFound
	}
	if !task.ValidBillingPassword(password) {
		return PasswordReset{}, fmt.Errorf("%w: password must be 8–64 letters, digits or !@#%%^*_.+=?~-", ErrInvalid)
	}
	result, err := s.Get(ctx, actor, id)
	if err != nil {
		return PasswordReset{}, err
	}
	if result.Status != "succeeded" || result.Instance == nil {
		return PasswordReset{}, ErrInstanceNotReady
	}
	vm := result.Instance
	request := task.BillingPasswordTask{
		ResetPasswordTaskRequest: admin.ResetPasswordTaskRequest{InstanceId: vm.ID, ProviderId: vm.ProviderID},
		ProvisionID:              result.ProvisionID,
	}
	job, created, err := s.queuePassword(ctx, s.db, request, password)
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

func (s *Service) GetPasswordReset(ctx context.Context, actor Actor, id string, taskID uint) (PasswordReset, error) {
	if actor.BoundProviderID == 0 || taskID == 0 {
		return PasswordReset{}, ErrNotFound
	}
	result, err := s.Get(ctx, actor, id)
	if err != nil {
		return PasswordReset{}, err
	}
	if result.Status != "succeeded" || result.Instance == nil {
		return PasswordReset{}, ErrInstanceNotReady
	}
	var job admin.Task
	err = s.db.WithContext(ctx).Select("id", "status", "task_data").
		Where("id = ? AND instance_id = ? AND provider_id = ? AND task_type = ?", taskID, result.Instance.ID, actor.BoundProviderID, "reset-password").Take(&job).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return PasswordReset{}, ErrNotFound
	}
	if err != nil {
		return PasswordReset{}, err
	}
	var req task.BillingPasswordTask
	if json.Unmarshal([]byte(job.TaskData), &req) != nil || req.ProvisionID != result.ProvisionID {
		return PasswordReset{}, ErrNotFound
	}
	return passwordResetResult(job), nil
}

func passwordResetResult(job admin.Task) PasswordReset {
	status := "unknown"
	switch job.Status {
	case "pending":
		status = "queued"
	case "processing", "running", "cancelling":
		status = "running"
	case "completed":
		status = "succeeded"
	case "cancelled":
		status = "cancelled"
	case "failed", "timeout":
		status = "failed"
	}
	return PasswordReset{TaskID: job.ID, Status: status}
}
