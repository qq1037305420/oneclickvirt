package provision

import (
	"context"
	"errors"
	"fmt"
	"time"

	providerModel "oneclickvirt/model/provider"
	trafficService "oneclickvirt/service/traffic"

	"gorm.io/gorm"
)

var (
	ErrInstanceNotReady = errors.New("the provision does not have a live instance")
	ErrMeteringDisabled = errors.New("turn on traffic metering for the provider before setting a quota")
)

// Bound billable values to a range that survives conversion and JSON consumers.
func validTrafficLimit(mb int64) bool { return mb >= 0 && mb <= 1<<40 }

type Traffic struct {
	LimitMB         int64     `json:"limitMB"`
	UsedMB          *float64  `json:"usedMB"`
	RemainingMB     *float64  `json:"remainingMB"`
	MeteringEnabled bool      `json:"meteringEnabled"`
	OverQuota       bool      `json:"overQuota"`
	Limited         bool      `json:"limited"`
	LimitReason     string    `json:"limitReason,omitempty"`
	CycleStart      time.Time `json:"cycleStart"`
	ResetsAt        time.Time `json:"resetsAt"`
}

func trafficNode(db *gorm.DB, id uint) (p providerModel.Provider, err error) {
	err = db.Select("id", "enable_traffic_control", "traffic_limited", "traffic_reset_day").Take(&p, id).Error
	return
}

func requireMetering(db *gorm.DB, id uint) (providerModel.Provider, error) {
	p, err := trafficNode(db, id)
	if err == nil && !p.EnableTrafficControl {
		err = ErrMeteringDisabled
	}
	return p, err
}

func (s *Service) readyInstance(ctx context.Context, actor Actor, id string) (Instance, error) {
	result, err := s.Get(ctx, actor, id)
	if err != nil {
		return Instance{}, err
	}
	if result.Status != "succeeded" || result.Instance == nil {
		return Instance{}, ErrInstanceNotReady
	}
	return *result.Instance, nil
}

func (s *Service) GetTraffic(ctx context.Context, actor Actor, id string) (Traffic, error) {
	ref, err := s.readyInstance(ctx, actor, id)
	if err != nil {
		return Traffic{}, err
	}
	return s.getInstanceTraffic(ctx, ref)
}

func (s *Service) getInstanceTraffic(ctx context.Context, ref Instance) (Traffic, error) {
	db := s.db.WithContext(ctx)
	p, err := trafficNode(db, ref.ProviderID)
	if err != nil {
		return Traffic{}, err
	}
	var vm providerModel.Instance
	err = db.Select("id", "max_traffic", "traffic_limited", "traffic_limit_reason").
		Where("id = ? AND provider_id = ?", ref.ID, ref.ProviderID).Take(&vm).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Traffic{}, ErrInstanceNotReady
	}
	if err != nil {
		return Traffic{}, err
	}
	start, end := trafficService.CurrentTrafficWindow(p.TrafficResetDay, time.Now())
	out := Traffic{LimitMB: vm.MaxTraffic, MeteringEnabled: p.EnableTrafficControl,
		Limited: vm.TrafficLimited || p.TrafficLimited, LimitReason: vm.TrafficLimitReason,
		CycleStart: start, ResetsAt: end}
	if p.TrafficLimited {
		out.LimitReason = "provider"
	}
	if p.EnableTrafficControl {
		stats, err := trafficService.NewQueryService().GetInstanceCurrentCycleTraffic(ref.ID)
		if err != nil {
			return Traffic{}, err
		}
		out.UsedMB = &stats.ActualUsageMB
		if out.LimitMB > 0 {
			out.OverQuota = stats.ActualUsageMB >= float64(out.LimitMB)
			remaining := max(0, float64(out.LimitMB)-stats.ActualUsageMB)
			out.RemainingMB = &remaining
		}
	}
	return out, nil
}

func (s *Service) SetTrafficLimit(ctx context.Context, actor Actor, id string, mb int64) error {
	if !validTrafficLimit(mb) {
		return fmt.Errorf("%w: trafficLimitMB out of range", ErrInvalid)
	}
	ref, err := s.readyInstance(ctx, actor, id)
	if err != nil {
		return err
	}
	return s.setInstanceTrafficLimit(ctx, actor, ref, mb)
}

func (s *Service) setInstanceTrafficLimit(ctx context.Context, actor Actor, ref Instance, mb int64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := verifyProvider(tx, actor, ref.ProviderID, true); err != nil {
			return err
		}
		if mb > 0 {
			if _, err := requireMetering(tx, ref.ProviderID); err != nil {
				return err
			}
		}
		var vm providerModel.Instance
		err := tx.Select("id", "max_traffic").Where("id = ? AND provider_id = ?", ref.ID, ref.ProviderID).Take(&vm).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrInstanceNotReady
		}
		if err != nil {
			return err
		}
		if vm.MaxTraffic == mb {
			return nil
		}
		return tx.Model(&vm).Where("provider_id = ?", ref.ProviderID).Update("max_traffic", mb).Error
	})
}

// KeepStopped turns a policy stop into an explicit stop without scheduling
// another stop. The recovery scheduler claims the same row conditionally.
// If recovery won first, return a conflict rather than saying it stayed off.
func (s *Service) KeepStopped(ctx context.Context, actor Actor, id string) (bool, error) {
	ref, err := s.readyInstance(ctx, actor, id)
	if err != nil {
		return false, err
	}
	return s.keepInstanceStopped(ctx, ref)
}

func (s *Service) keepInstanceStopped(ctx context.Context, ref Instance) (bool, error) {
	db := s.db.WithContext(ctx)
	q := db.Model(&providerModel.Instance{}).Where("id = ? AND provider_id = ? AND status = ?", ref.ID, ref.ProviderID, "stopped")
	result := q.Updates(map[string]any{"traffic_stopped": false, "traffic_stopped_at": nil, "desired_state": providerModel.InstanceDesiredStateStopped})
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected != 0 {
		return true, nil
	}
	var count int64
	if err := q.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}
