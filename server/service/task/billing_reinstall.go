package task

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	adminModel "oneclickvirt/model/admin"
	providerModel "oneclickvirt/model/provider"
	provisionModel "oneclickvirt/model/provision"
)

var ErrBillingReinstallBusy = errors.New("instance does not accept a reinstall")

func (s *TaskService) QueueBillingReinstall(ctx context.Context, db *gorm.DB, node, instanceID, creationTask uint, raw string) (job adminModel.Task, err error) {
	var options []*sql.TxOptions
	if db.Dialector.Name() == "mysql" {
		options = append(options, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	}
	var input billingReinstallData
	if err := json.Unmarshal([]byte(raw), &input); err != nil {
		return job, err
	}
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var vm providerModel.Instance
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "status", "user_id", "provider_id", "instance_type").Where("id = ? AND provider_id = ?", instanceID, node).Take(&vm).Error; err != nil {
			return ErrBillingReinstallBusy
		}
		var active adminModel.Task
		err := tx.Where("instance_id = ? AND provider_id = ? AND task_type = ? AND status IN ?", instanceID, node, "reset", []string{mainTaskStatusPending, mainTaskStatusProcessing, mainTaskStatusRunning, mainTaskStatusCancelling}).Take(&active).Error
		if err == nil {
			var previous billingReinstallData
			if json.Unmarshal([]byte(active.TaskData), &previous) == nil && input == previous {
				job = active
				return nil
			}
			return ErrBillingReinstallBusy
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var count int64
		if err := tx.Model(&adminModel.Task{}).Where("id = ? AND provider_id = ? AND task_type = 'create' AND instance_id = ?", creationTask, node, instanceID).Count(&count).Error; err != nil {
			return err
		}
		if count != 1 || (vm.Status != "running" && vm.Status != "stopped") {
			return ErrBillingReinstallBusy
		}
		payload := map[string]any{}
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			return err
		}
		payload["instanceId"] = instanceID
		payload["providerId"] = node
		encoded, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		job = adminModel.Task{UserID: vm.UserID, ProviderID: &node, InstanceID: &instanceID, TaskType: "reset", Status: mainTaskStatusPending, TaskData: string(encoded), TimeoutDuration: 1800, EstimatedDuration: s.calculateEstimatedDuration("reset", vm.InstanceType)}
		return s.insertTaskInTx(tx, &job)
	}, options...)
	return
}

type billingReinstallData struct {
	ProvisionID  string `json:"billingReinstallProvisionId"`
	CreationTask uint   `json:"billingCreationTaskId"`
	Image        string `json:"resetImage"`
}

// Transfer the existing order's creation result and the native replacement in
// one transaction. A rollback leaves the original correlation intact.
func transferBillingReinstall(tx *gorm.DB, raw string, node, oldID, newID uint) error {
	var in billingReinstallData
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return err
	}
	if in.ProvisionID == "" {
		return nil
	}
	order := tx.Model(&provisionModel.Request{}).Select("task_id").Where("id = ? AND provider_id = ? AND task_id = ?", in.ProvisionID, node, in.CreationTask)
	res := tx.Model(&adminModel.Task{}).Where("id IN (?) AND task_type = 'create' AND status = 'completed' AND provider_id = ? AND instance_id = ?", order, node, oldID).Update("instance_id", newID)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return errors.New("billing provision no longer references this instance")
	}
	return nil
}
