// Package trafficfinal collects counters before lifecycle operations. It does
// not enforce limits or enqueue more lifecycle tasks while one already owns the guest.
package trafficfinal

import (
	"context"
	"errors"
	"fmt"
	"oneclickvirt/global"
	monitoringModel "oneclickvirt/model/monitoring"
	providerModel "oneclickvirt/model/provider"
	"oneclickvirt/service/agent"
	"oneclickvirt/service/pmacct"
	"time"

	"go.uber.org/zap"
)

func Collect(ctx context.Context, instanceID uint) error {
	return collect(ctx, instanceID, false)
}

// CollectForDeletion allows deletion when the Agent explicitly returns no
// final counter. A deleted guest cannot provide that sample later; previously
// saved samples stay intact. Other failures (including pmacct) still block.
func CollectForDeletion(ctx context.Context, instanceID uint) error {
	return collect(ctx, instanceID, true)
}

func collect(ctx context.Context, instanceID uint, allowMissingAgentCounter bool) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	db := global.APP_DB.WithContext(ctx)
	var instance providerModel.Instance
	if err := db.First(&instance, instanceID).Error; err != nil {
		return err
	}
	var agentCount int64
	if err := db.Model(&monitoringModel.AgentMonitor{}).Where("instance_id = ?", instanceID).Count(&agentCount).Error; err != nil {
		return err
	}
	if agentCount > 0 {
		config, err := agent.GetMonitoringConfig(db, instance.ProviderID)
		if err != nil {
			return err
		}
		if err := agent.NewSyncService(ctx, db).SyncInstanceTraffic(instanceID, config); err != nil {
			if !allowMissingAgentCounter || !errors.Is(err, agent.ErrFinalTrafficCounterMissing) {
				return fmt.Errorf("最终 Agent 流量采集失败，已保留记录: %w", err)
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if global.APP_LOG != nil {
				global.APP_LOG.Warn("删除前未取得最终 Agent 流量计数，保留已采集数据，继续删除",
					zap.Uint("instanceId", instanceID), zap.Error(err))
			}
		}
	}
	return pmacct.NewServiceWithContext(ctx).CollectInstanceTraffic(instanceID)
}
