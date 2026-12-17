package provision

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"oneclickvirt/global"
	adminModel "oneclickvirt/model/admin"
	providerModel "oneclickvirt/model/provider"
	provisionModel "oneclickvirt/model/provision"

	"gorm.io/gorm"
)

// LookupDomain serves read-only HTTP lookups without starting the task worker.
func LookupDomain(ctx context.Context, actor Actor, providerID uint, domain string) (Result, error) {
	return (&Service{db: global.APP_DB}).ByDomain(ctx, actor, providerID, domain)
}

// ByDomain is an exact, node-scoped lookup of an owned Provision order.
// Once bound, only the current live instance identity can match.
func (s *Service) ByDomain(ctx context.Context, actor Actor, providerID uint, domain string) (Result, error) {
	if err := s.available(actor); err != nil {
		return Result{}, err
	}
	if providerID == 0 || !namePattern.MatchString(domain) {
		return Result{}, ErrInvalid
	}
	db := s.db.WithContext(ctx)
	// Read the live instance and the order on one snapshot. Otherwise a worker
	// binding the new instance between the two reads could briefly look absent.
	var options []*sql.TxOptions
	switch db.Dialector.Name() {
	case "mysql", "postgres":
		options = append(options, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	}
	var result Result
	err := db.Transaction(func(tx *gorm.DB) error {
		var err error
		result, err = s.byDomainSnapshot(tx, actor, providerID, domain)
		return err
	}, options...)
	return result, err
}

func (s *Service) byDomainSnapshot(db *gorm.DB, actor Actor, providerID uint, domain string) (Result, error) {
	if err := verifyProvider(db, actor, providerID, false); err != nil {
		return Result{}, err
	}
	var instances []providerModel.Instance
	if err := db.Model(&providerModel.Instance{}).Select("id, name").
		Where("provider_id = ? AND name = ?", providerID, domain).Find(&instances).Error; err != nil {
		return Result{}, err
	}
	var instanceID uint
	for _, instance := range instances {
		// MySQL/MariaDB may use case-insensitive collations.
		if instance.Name != domain {
			continue
		}
		if instanceID != 0 {
			return Result{}, ErrConflict
		}
		instanceID = instance.ID
	}

	var rows []provisionModel.Request
	query := db.Where("operator_id = ? AND provider_id = ?", actor.OperatorID, providerID)
	if instanceID == 0 {
		legacy, err := queuedLegacyDomains(db, actor.OperatorID, providerID, domain)
		if err != nil {
			return Result{}, err
		}
		if len(legacy) == 0 {
			query = query.Where("instance_id IS NULL AND domain_hash = ?", digest(domain))
		} else {
			query = query.Where("instance_id IS NULL AND (domain_hash = ? OR id IN ?)", digest(domain), legacy)
		}
	} else {
		query = query.Where("instance_id = ? OR (instance_id IS NULL AND domain_hash = ?)", instanceID, digest(domain))
	}
	if err := query.Limit(2).Find(&rows).Error; err != nil {
		return Result{}, err
	}
	if len(rows) == 0 {
		return Result{}, ErrNotFound
	}
	if len(rows) != 1 || (instanceID != 0 && rows[0].InstanceID == nil) {
		// In particular, never let an unbound request claim an already
		// existing guest on this node based on its name alone.
		return Result{}, ErrConflict
	}
	result, err := s.render(db, actor, rows[0])
	if err != nil {
		return Result{}, err
	}
	if result.Status == "succeeded" && (result.Instance == nil || result.Instance.Name != domain) {
		return Result{}, ErrNotFound
	}
	if result.InstanceID != nil && (instanceID == 0 || *result.InstanceID != instanceID) {
		return Result{}, ErrNotFound
	}
	result.Domain = domain
	return result, nil
}

// Requests admitted before domain_hash existed can still be queued on upgrade.
// Read only matching live create tasks, without depending on SQL JSON operators.
func queuedLegacyDomains(db *gorm.DB, operatorID, providerID uint, domain string) ([]string, error) {
	const maxLegacyQueued = 500
	var rows []struct{ ID, TaskData string }
	if err := db.Table("provision_requests").Select("provision_requests.id, tasks.task_data").
		Joins("JOIN tasks ON tasks.id = provision_requests.task_id AND tasks.provider_id = provision_requests.provider_id").
		Where("provision_requests.operator_id = ? AND provision_requests.provider_id = ?", operatorID, providerID).
		Where("provision_requests.instance_id IS NULL AND provision_requests.domain_hash IS NULL").
		Where("tasks.deleted_at IS NULL AND tasks.task_type = ?", "create").
		Where("tasks.status IN ?", []string{"pending", "processing", "running", "cancelling"}).
		Limit(maxLegacyQueued + 1).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) > maxLegacyQueued {
		return nil, fmt.Errorf("%w: too many legacy create jobs to verify domain", ErrUnavailable)
	}
	var ids []string
	for _, row := range rows {
		var input adminModel.CreateInstanceTaskRequest
		if err := json.Unmarshal([]byte(row.TaskData), &input); err != nil {
			return nil, fmt.Errorf("%w: malformed legacy create job", ErrUnavailable)
		}
		if input.Name == domain && input.ProvisionID == row.ID && input.ProviderId == providerID {
			ids = append(ids, row.ID)
		}
	}
	return ids, nil
}
