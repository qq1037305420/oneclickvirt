package provision

import (
	"context"
	"encoding/json"
	"errors"

	"gorm.io/gorm"
	"oneclickvirt/model/admin"
	"oneclickvirt/service/task"
)

type ReinstallResult = PasswordReset

type reinstallInput struct {
	ProvisionID  string `json:"billingReinstallProvisionId"`
	CreationTask uint   `json:"billingCreationTaskId"`
	Image        string `json:"resetImage"`
}

func (s *Service) Reinstall(ctx context.Context, actor Actor, id, image string) (ReinstallResult, error) {
	if actor.BoundProviderID == 0 {
		return ReinstallResult{}, ErrNotFound
	}
	if !imagePattern.MatchString(image) {
		return ReinstallResult{}, ErrInvalid
	}
	order, err := s.Get(ctx, actor, id)
	if err != nil {
		return ReinstallResult{}, err
	}
	if order.Status != "succeeded" || order.Instance == nil {
		return ReinstallResult{}, ErrInstanceNotReady
	}
	req := reinstallInput{order.ProvisionID, order.TaskID, image}
	raw, _ := json.Marshal(req)
	ref := order.Instance
	job, err := task.GetTaskService().QueueBillingReinstall(ctx, s.db, ref.ProviderID, ref.ID, order.TaskID, string(raw))
	if errors.Is(err, task.ErrBillingReinstallBusy) {
		return ReinstallResult{}, ErrInstanceNotReady
	}
	if err != nil {
		return ReinstallResult{}, ErrQueue
	}
	if s.notify != nil {
		s.notify()
	}
	return passwordResetResult(job), nil
}

func (s *Service) ReinstallStatus(ctx context.Context, actor Actor, id string, taskID uint) (ReinstallResult, error) {
	if actor.BoundProviderID == 0 || taskID == 0 {
		return ReinstallResult{}, ErrNotFound
	}
	order, err := s.Get(ctx, actor, id)
	if err != nil {
		return ReinstallResult{}, err
	}
	var job admin.Task
	err = s.db.WithContext(ctx).Select("id", "status", "task_data").Where("id = ? AND provider_id = ? AND task_type = ?", taskID, actor.BoundProviderID, "reset").Take(&job).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ReinstallResult{}, ErrNotFound
	}
	if err != nil {
		return ReinstallResult{}, err
	}
	var in reinstallInput
	if json.Unmarshal([]byte(job.TaskData), &in) != nil || in.ProvisionID != order.ProvisionID || in.CreationTask != order.TaskID {
		return ReinstallResult{}, ErrNotFound
	}
	return passwordResetResult(job), nil
}
