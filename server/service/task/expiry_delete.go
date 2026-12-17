package task

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"oneclickvirt/constant"
	adminModel "oneclickvirt/model/admin"
	providerModel "oneclickvirt/model/provider"
	consoleService "oneclickvirt/service/console"
)

func expiryDeletionEligible(db *gorm.DB, instance providerModel.Instance, providerID uint, now time.Time) (bool, error) {
	if instance.ProviderID != providerID || instance.ExpiresAt == nil || instance.ExpiresAt.After(now) {
		return false, nil
	}
	var provider providerModel.Provider
	if err := db.Select("instance_expiry_action").First(&provider, providerID).Error; err != nil {
		return false, err
	}
	return provider.InstanceExpiryAction == providerModel.InstanceExpiryActionDelete || provider.InstanceExpiryAction == "", nil
}

// QueueExpiredInstanceDeletion rechecks the live expiry under the same row lock
// used for other lifecycle tasks. Only the normal delete worker may remove the
// record, after the provider confirms its guest cleanup.
func (s *TaskService) QueueExpiredInstanceDeletion(ctx context.Context, db *gorm.DB, instanceID, providerID uint) (bool, error) {
	var options []*sql.TxOptions
	if db.Dialector.Name() == "mysql" {
		options = append(options, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	}
	queued := false
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var instance providerModel.Instance
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&instance, instanceID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if constant.IsBusyStatus(instance.Status) || instance.Status == constant.InstanceStatusDeleted {
			return nil
		}
		eligible, err := expiryDeletionEligible(tx, instance, providerID, time.Now())
		if err != nil || !eligible {
			return err
		}
		data, err := json.Marshal(adminModel.DeleteInstanceTaskRequest{
			InstanceId: instanceID, ProviderId: providerID, AdminOperation: true, ExpiryDeletion: true,
		})
		if err != nil {
			return err
		}
		job := adminModel.Task{
			UserID: instance.UserID, ProviderID: &providerID, InstanceID: &instanceID,
			TaskType: "delete", Status: mainTaskStatusPending, TaskData: string(data),
			StatusMessage:     "实例已到期，按节点策略自动删除",
			TimeoutDuration:   s.getDefaultTimeout("delete"),
			EstimatedDuration: s.calculateEstimatedDuration("delete", instance.InstanceType),
		}
		if err := s.insertTaskInTx(tx, &job); err != nil {
			return err
		}
		queued = true
		return nil
	}, options...)
	if err == nil && queued {
		consoleService.InvalidateInstanceConsoleCaches(instanceID)
	}
	return queued && err == nil, err
}
