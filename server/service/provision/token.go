package provision

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"gorm.io/gorm"
	authModel "oneclickvirt/model/auth"
	"strings"
	"time"
)

type TokenInput struct {
	Name       string `json:"name"`
	ProviderID uint   `json:"providerId"`
	ExpireDays int    `json:"expireDays"`
}

type TokenInfo struct {
	ID         uint       `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"tokenPrefix" gorm:"column:token_prefix"`
	ProviderID uint       `json:"providerId"`
	ExpiresAt  *time.Time `json:"expiresAt"`
}

func (s *Service) CreateToken(ctx context.Context, actor Actor, username, role string, req TokenInput) (TokenInfo, string, error) {
	if err := s.available(actor); err != nil {
		return TokenInfo{}, "", err
	}
	name := strings.TrimSpace(req.Name)
	if actor.BoundProviderID != 0 || (role != "normal_admin" && role != "admin") ||
		name == "" || len(name) > 128 || req.ProviderID == 0 || req.ExpireDays < 1 || req.ExpireDays > 90 {
		return TokenInfo{}, "", fmt.Errorf("%w: name, providerId and expireDays (1–90) required", ErrInvalid)
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return TokenInfo{}, "", err
	}
	raw := hex.EncodeToString(random[:])
	expiry := time.Now().UTC().Add(time.Duration(req.ExpireDays) * 24 * time.Hour)
	model := authModel.ApiToken{UserID: actor.OperatorID, Username: username, UserType: role, Name: name,
		Token: digest(raw), TokenPrefix: "tk_" + raw[:8] + "...", ExpiresAt: &expiry, Status: 1,
		Purpose: authModel.APITokenPurposeProvision, ProviderID: req.ProviderID}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := verifyProvider(tx, actor, req.ProviderID, true); err != nil {
			return err
		}
		return tx.Create(&model).Error
	})
	if err != nil {
		return TokenInfo{}, "", err
	}
	return TokenInfo{model.ID, model.Name, model.TokenPrefix, model.ProviderID, model.ExpiresAt}, raw, nil
}

func (s *Service) ListTokens(ctx context.Context, actor Actor) ([]TokenInfo, error) {
	if err := s.available(actor); err != nil {
		return nil, err
	}
	out := make([]TokenInfo, 0)
	err := s.db.WithContext(ctx).Model(&authModel.ApiToken{}).
		Select("id", "name", "token_prefix", "provider_id", "expires_at").
		Where("user_id = ? AND purpose = ?", actor.OperatorID, authModel.APITokenPurposeProvision).Order("id DESC").Find(&out).Error
	return out, err
}

func (s *Service) RevokeToken(ctx context.Context, actor Actor, id uint) error {
	if err := s.available(actor); err != nil {
		return err
	}
	result := s.db.WithContext(ctx).Unscoped().Where("id = ? AND user_id = ? AND purpose = ?", id, actor.OperatorID, authModel.APITokenPurposeProvision).Delete(&authModel.ApiToken{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrNotFound
	}
	return nil
}

func (s *Service) CheckTokenNode(ctx context.Context, actor Actor) error {
	if err := s.available(actor); err != nil {
		return err
	}
	if actor.BoundProviderID == 0 {
		return ErrNotFound
	}
	return verifyProvider(s.db.WithContext(ctx), actor, actor.BoundProviderID, false)
}
