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

var (
	ErrBillingReinstallBusy  = errors.New("instance does not accept a reinstall")
	ErrDirectReinstallTarget = errors.New("direct reinstall instance scope changed")
)

func (s *TaskService) QueueDirectReinstall(ctx context.Context, db *gorm.DB, node, instanceID, actor, owner uint, domain, image string) (adminModel.Task, error) {
	if node == 0 || instanceID == 0 || actor == 0 || domain == "" || image == "" {
		return adminModel.Task{}, ErrDirectReinstallTarget
	}
	input := billingReinstallData{Image: image, DirectActor: actor, DirectInstance: instanceID, DirectDomain: domain}
	raw, err := json.Marshal(input)
	if err != nil {
		return adminModel.Task{}, err
	}
	return s.queueBillingReinstall(ctx, db, node, instanceID, 0, owner, string(raw))
}

func (s *TaskService) QueueBillingReinstall(ctx context.Context, db *gorm.DB, node, instanceID, creationTask uint, raw string) (job adminModel.Task, err error) {
	return s.queueBillingReinstall(ctx, db, node, instanceID, creationTask, 0, raw)
}

func (s *TaskService) queueBillingReinstall(ctx context.Context, db *gorm.DB, node, instanceID, creationTask, owner uint, raw string) (job adminModel.Task, err error) {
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
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "name", "status", "user_id", "provider_id", "instance_type").Where("id = ? AND provider_id = ?", instanceID, node).Take(&vm).Error; err != nil {
			return ErrBillingReinstallBusy
		}
		if input.DirectActor != 0 {
			if input.DirectInstance != vm.ID || input.DirectDomain != vm.Name {
				return ErrDirectReinstallTarget
			}
			if owner != 0 {
				var nodeRecord providerModel.Provider
				if err := tx.Select("id").Where("id = ? AND owner_admin_id = ?", node, owner).Take(&nodeRecord).Error; err != nil {
					if errors.Is(err, gorm.ErrRecordNotFound) {
						return ErrDirectReinstallTarget
					}
					return err
				}
			}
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
		if input.CreationTask != creationTask || (vm.Status != "running" && vm.Status != "stopped") {
			return ErrBillingReinstallBusy
		}
		if input.DirectActor == 0 {
			if _, err := billingReinstallOrder(tx, input, node, instanceID); err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrBillingReinstallBusy
				}
				return err
			}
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
	ProvisionID    string `json:"billingReinstallProvisionId"`
	CreationTask   uint   `json:"billingCreationTaskId"`
	Image          string `json:"resetImage"`
	DirectActor    uint   `json:"directReinstallActorId,omitempty"`
	DirectInstance uint   `json:"directReinstallInstanceId,omitempty"`
	DirectDomain   string `json:"directReinstallDomain,omitempty"`
}

// billingReinstallOrder verifies that the order is already completed and owns the
// current instance. Use the original task only for pre-migration orders.
func billingReinstallOrder(tx *gorm.DB, in billingReinstallData, node, currentID uint) (provisionModel.Request, error) {
	var order provisionModel.Request
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ? AND provider_id = ? AND task_id = ?", in.ProvisionID, node, in.CreationTask).Take(&order).Error
	if err != nil {
		return order, err
	}
	if order.CompletedAt != nil {
		if order.InstanceID == nil || *order.InstanceID != currentID {
			return order, gorm.ErrRecordNotFound
		}
		return order, nil
	}
	var legacy adminModel.Task
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("completed_at", "updated_at").
		Where("id = ? AND task_type = ? AND status = ? AND provider_id = ? AND instance_id = ?",
			order.TaskID, "create", "completed", node, currentID).Take(&legacy).Error; err != nil {
		return order, err
	}
	order.CompletedAt = legacy.CompletedAt
	if order.CompletedAt == nil {
		order.CompletedAt = &legacy.UpdatedAt
	}
	return order, nil
}

// Transfer the order's durable result and the native replacement together.
// If its historical task has been deleted, the order remains authoritative.
func transferBillingReinstall(tx *gorm.DB, raw string, node, oldID, newID uint) error {
	var in billingReinstallData
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return err
	}
	if in.DirectActor != 0 {
		if in.DirectInstance != oldID {
			return ErrDirectReinstallTarget
		}
		return transferDirectReinstallOrders(tx, node, oldID, newID)
	}
	if in.ProvisionID == "" {
		return nil
	}
	order, err := billingReinstallOrder(tx, in, node, oldID)
	if err != nil {
		return err
	}
	return moveReinstallOrder(tx, order, node, oldID, newID)
}

// Direct reinstalls do not require an order, but existing integrations that
// track an order still see its replacement. Match the proven old row identity,
// not the user-visible name, and keep the changes in the reset transaction.
func transferDirectReinstallOrders(tx *gorm.DB, node, oldID, newID uint) error {
	var orders []provisionModel.Request
	legacy := tx.Model(&adminModel.Task{}).Select("id").
		Where("task_type = ? AND status = ? AND provider_id = ? AND instance_id = ?", "create", "completed", node, oldID)
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("provider_id = ?", node).
		Where("(instance_id = ? AND completed_at IS NOT NULL) OR (completed_at IS NULL AND (instance_id IS NULL OR instance_id = ?) AND task_id IN (?))", oldID, oldID, legacy).
		Order("id").Find(&orders).Error; err != nil {
		return err
	}
	for _, order := range orders {
		if order.CompletedAt == nil {
			var err error
			order, err = billingReinstallOrder(tx, billingReinstallData{ProvisionID: order.ID, CreationTask: order.TaskID}, node, oldID)
			if err != nil {
				return err
			}
		}
		if err := moveReinstallOrder(tx, order, node, oldID, newID); err != nil {
			return err
		}
	}
	return nil
}

func moveReinstallOrder(tx *gorm.DB, order provisionModel.Request, node, oldID, newID uint) error {
	if err := tx.Model(&provisionModel.Request{}).
		Where("id = ? AND provider_id = ? AND task_id = ?", order.ID, node, order.TaskID).
		Updates(map[string]any{"instance_id": newID, "completed_at": order.CompletedAt}).Error; err != nil {
		return err
	}
	return tx.Model(&adminModel.Task{}).
		Where("id = ? AND task_type = ? AND status = ? AND provider_id = ? AND instance_id = ?",
			order.TaskID, "create", "completed", node, oldID).
		Update("instance_id", newID).Error
}
