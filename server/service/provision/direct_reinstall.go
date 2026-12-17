package provision

import (
	"context"
	"encoding/json"
	"errors"

	"oneclickvirt/model/admin"
	"oneclickvirt/service/task"

	"gorm.io/gorm"
)

type DirectReinstallResult struct {
	ReinstallResult
	InstanceID uint `json:"instanceId,omitempty"` // Only a successful, current replacement is returned.
}

func (s *Service) ReinstallInstance(ctx context.Context, actor Actor, node, id uint, domain, image string) (DirectReinstallResult, error) {
	if !imagePattern.MatchString(image) {
		return DirectReinstallResult{}, ErrInvalid
	}
	if _, err := s.directPortTarget(ctx, actor, node, id, domain); err != nil {
		return DirectReinstallResult{}, err
	}
	job, err := task.GetTaskService().QueueDirectReinstall(ctx, s.db, node, id, actor.OperatorID, actor.ProviderOwnerID, domain, image)
	if errors.Is(err, task.ErrDirectReinstallTarget) {
		return DirectReinstallResult{}, ErrNotFound
	}
	if errors.Is(err, task.ErrBillingReinstallBusy) {
		return DirectReinstallResult{}, ErrInstanceNotReady
	}
	if err != nil {
		return DirectReinstallResult{}, ErrQueue
	}
	if s.notify != nil {
		s.notify()
	}
	return DirectReinstallResult{ReinstallResult: passwordResetResult(job)}, nil
}

func (s *Service) InstanceReinstallStatus(ctx context.Context, actor Actor, node, id uint, domain string, taskID uint) (DirectReinstallResult, error) {
	if err := s.available(actor); err != nil {
		return DirectReinstallResult{}, err
	}
	if actor.BoundProviderID != 0 || node == 0 || id == 0 || taskID == 0 || !namePattern.MatchString(domain) {
		return DirectReinstallResult{}, ErrNotFound
	}
	db := s.db.WithContext(ctx)
	if err := verifyProvider(db, actor, node, false); err != nil {
		return DirectReinstallResult{}, err
	}
	var job admin.Task
	if err := db.Select("id", "status", "task_data", "instance_id").
		Where("id = ? AND provider_id = ? AND task_type = ?", taskID, node, "reset").Take(&job).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return DirectReinstallResult{}, ErrNotFound
		}
		return DirectReinstallResult{}, err
	}
	var in struct {
		Actor    uint   `json:"directReinstallActorId"`
		Original uint   `json:"directReinstallInstanceId"`
		Domain   string `json:"directReinstallDomain"`
	}
	if json.Unmarshal([]byte(job.TaskData), &in) != nil || in.Actor != actor.OperatorID || in.Original != id || in.Domain != domain {
		return DirectReinstallResult{}, ErrNotFound
	}
	out := DirectReinstallResult{ReinstallResult: passwordResetResult(job)}
	if out.Status == "succeeded" && job.InstanceID != nil && *job.InstanceID != id {
		if _, err := s.directPortTarget(ctx, actor, node, *job.InstanceID, domain); err == nil {
			out.InstanceID = *job.InstanceID
		} else if !errors.Is(err, ErrNotFound) {
			return DirectReinstallResult{}, err
		}
	}
	return out, nil
}
