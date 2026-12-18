//go:build dbintegration

package dbconnect_test

import (
	"context"
	"testing"
	"time"

	"oneclickvirt/global"
	"oneclickvirt/model/monitoring"
	"oneclickvirt/model/provider"
	"oneclickvirt/service/traffic"
	"oneclickvirt/utils/dbconnect"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

func TestPostgreSQLDailyTrafficAggregation(t *testing.T) {
	db, _, err := dbconnect.Open(context.Background(), livePostgresSettings(t), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer closePostgresDB(t, db)
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	for _, stmt := range []string{
		`CREATE SCHEMA ocv_daily_traffic_test`,
		`SET LOCAL search_path TO ocv_daily_traffic_test`,
		`CREATE TABLE instances (id bigint PRIMARY KEY, provider_id bigint, user_id bigint)`,
		`INSERT INTO instances VALUES (1, 2, 3)`,
	} {
		if err := tx.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.AutoMigrate(&provider.Provider{}, &monitoring.PmacctTrafficRecord{}, &monitoring.InstanceTrafficHistory{}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Create(&provider.Provider{ID: 2, UUID: "fixture", Name: "test", Type: "lxd", EnableTrafficControl: true}).Error; err != nil {
		t.Fatal(err)
	}
	oldDB, oldLog := global.APP_DB, global.APP_LOG
	global.APP_DB, global.APP_LOG = tx, zap.NewNop()
	defer func() { global.APP_DB, global.APP_LOG = oldDB, oldLog }()
	svc := traffic.NewAggregationService()
	for i := 1; i <= 2; i++ {
		rec := monitoring.PmacctTrafficRecord{InstanceID: 1, ProviderID: 2, UserID: 3,
			Year: 2026, Month: 12, Day: 16,
			Timestamp: time.Date(2026, 12, 16, i, 0, 0, 0, time.Local),
			RxBytes:   int64(i) << 20, TxBytes: int64(2*i) << 20}
		if err := tx.Create(&rec).Error; err != nil {
			t.Fatal(err)
		}
		if err := svc.AggregateDailyTraffic(2026, 12, 16); err != nil {
			t.Fatal(err)
		}
		var rows []monitoring.InstanceTrafficHistory
		if err := tx.Where("instance_id = ? AND year = ? AND month = ? AND day = ? AND hour = ?", 1, 2026, 12, 16, 0).Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0].TrafficIn != float64(i) || rows[0].TrafficOut != float64(2*i) || rows[0].TotalUsed != float64(3*i) {
			t.Fatalf("wrong daily aggregate on pass %d: %+v", i, rows)
		}
	}
}
