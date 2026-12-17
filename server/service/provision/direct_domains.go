package provision

import (
	"context"
	"errors"

	"gorm.io/gorm"
	"oneclickvirt/model/provider"
)

// DirectDomainTarget resolves an exact instance under the interactive actor's
// node scope. Legacy guests can have a nonzero user owner.
func (s *Service) DirectDomainTarget(ctx context.Context, actor Actor, node, id uint, name string) (Instance, uint, error) {
	vm, err := s.directPortTarget(ctx, actor, node, id, name)
	if err != nil {
		return Instance{}, 0, err
	}
	var guest provider.Instance
	err = s.db.WithContext(ctx).Select("id", "name", "user_id").
		Where("id = ? AND provider_id = ?", vm.ID, vm.ProviderID).Take(&guest).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && guest.Name != vm.Name) {
		return Instance{}, 0, ErrNotFound
	}
	if err != nil {
		return Instance{}, 0, err
	}
	return vm, guest.UserID, nil
}
