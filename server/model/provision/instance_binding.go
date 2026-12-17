package provision

import (
	"errors"
	"time"

	adminModel "oneclickvirt/model/admin"

	"gorm.io/gorm"
)

var errInstanceBinding = errors.New("Provision order no longer matches the instance creation")

// BindInstance runs in the same transaction as the creation of the instance row.
func BindInstance(tx *gorm.DB, id string, taskID, providerID, instanceID uint) error {
	if instanceID == 0 {
		return errInstanceBinding
	}
	result := tx.Model(&Request{}).
		Where("id = ? AND task_id = ? AND provider_id = ? AND instance_id IS NULL", id, taskID, providerID).
		Update("instance_id", instanceID)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errInstanceBinding
	}
	return nil
}

// MarkCompleted commits the durable success marker alongside the task's successful terminal transition.
func MarkCompleted(tx *gorm.DB, id string, taskID, providerID, instanceID uint, at time.Time) error {
	if instanceID == 0 {
		return errInstanceBinding
	}
	result := tx.Model(&Request{}).
		Where("id = ? AND task_id = ? AND provider_id = ? AND instance_id = ? AND completed_at IS NULL",
			id, taskID, providerID, instanceID).
		Update("completed_at", at)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errInstanceBinding
	}
	return nil
}

// BackfillCompletedInstances copies existing successful results after migration.
// Even a soft-deleted task can prove success. A missing, unfinished,
// cross-node or unrelated task cannot.
func BackfillCompletedInstances(db *gorm.DB) error {
	linkedTask := func(selection string) *gorm.DB {
		return db.Unscoped().Model(&adminModel.Task{}).Select(selection).
			Where("tasks.id = provision_requests.task_id AND tasks.provider_id = provision_requests.provider_id").
			Where("task_type = ? AND status = ? AND instance_id > ?", "create", "completed", 0)
	}
	return db.Model(&Request{}).Where("completed_at IS NULL").
		Where("EXISTS (?)", linkedTask("1")).
		Updates(map[string]any{
			"instance_id":  gorm.Expr("(?)", linkedTask("instance_id")),
			"completed_at": gorm.Expr("(?)", linkedTask("COALESCE(completed_at, updated_at)")),
		}).Error
}
