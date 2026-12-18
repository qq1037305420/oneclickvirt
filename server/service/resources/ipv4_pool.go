package resources

import (
	"errors"
	"fmt"

	providerModel "oneclickvirt/model/provider"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// AllocateIPv4Address reserves the first free address for an instance.
func AllocateIPv4Address(db *gorm.DB, providerID, instanceID uint) (string, error) {
	var entry providerModel.ProviderIPv4Pool
	err := db.Transaction(func(tx *gorm.DB) error {
		err := tx.Select("id", "address").
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("provider_id = ? AND is_allocated = ? AND deleted_at IS NULL", providerID, false).
			Order("id ASC").Take(&entry).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("地址池已耗尽，没有可用的IPv4地址")
		}
		if err != nil {
			return fmt.Errorf("查询可用IPv4地址失败: %w", err)
		}

		result := tx.Model(&providerModel.ProviderIPv4Pool{}).
			Where("id = ? AND is_allocated = ?", entry.ID, false).
			Updates(map[string]any{"is_allocated": true, "instance_id": instanceID})
		if result.Error != nil {
			return fmt.Errorf("分配IPv4地址失败: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			return fmt.Errorf("分配IPv4地址失败：地址已被占用")
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return entry.Address, nil
}
