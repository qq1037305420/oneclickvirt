package traffic

import (
	"context"
	"errors"
	"testing"

	"oneclickvirt/global"
	"oneclickvirt/model/admin"
	"oneclickvirt/model/monitoring"
	"oneclickvirt/model/provider"

	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestUserTrafficChangesDoNotTouchProvisionLifecycle(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1)
	oldDB, oldLog, oldScheduler := global.APP_DB, global.APP_LOG, global.APP_SCHEDULER
	global.APP_DB, global.APP_LOG, global.APP_SCHEDULER = db, zap.NewNop(), nil
	t.Cleanup(func() {
		global.APP_DB, global.APP_LOG, global.APP_SCHEDULER = oldDB, oldLog, oldScheduler
		_ = conn.Close()
	})
	if err := db.AutoMigrate(&provider.Provider{}, &monitoring.PmacctTrafficRecord{}, &admin.Task{}, &admin.SystemConfig{}); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE users (id INTEGER PRIMARY KEY, traffic_limited BOOLEAN, updated_at DATETIME, deleted_at DATETIME)`,
		`CREATE TABLE instances (id INTEGER PRIMARY KEY, user_id INTEGER, provider_id INTEGER, status TEXT, traffic_stopped BOOLEAN, traffic_stopped_at DATETIME, traffic_limited BOOLEAN, traffic_limit_reason TEXT, is_frozen BOOLEAN, frozen_reason TEXT, frozen_at DATETIME, deleted_at DATETIME, updated_at DATETIME)`,
		`INSERT INTO users (id, traffic_limited) VALUES (7, true), (8, false)`,
		`INSERT INTO instances (id,user_id,provider_id,status,traffic_stopped,traffic_limited,traffic_limit_reason) VALUES (10,7,1,'stopped',true,true,'user'),(11,0,1,'stopped',true,false,''),(12,8,1,'stopped',true,false,''),(13,0,2,'stopped',true,false,'')`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, node := range []provider.Provider{
		{ID: 1, Name: "open-node", Type: "docker"},
		{ID: 2, Name: "limited-node", Type: "docker", TrafficLimited: true},
	} {
		if err := db.Create(&node).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&monitoring.PmacctTrafficRecord{InstanceID: 11, ProviderID: 1, RxBytes: 1024}).Error; err != nil {
		t.Fatal(err)
	}
	limits := NewLimitService()
	if err := limits.SetUserTrafficLimit(0, "invalid"); !errors.Is(err, errSystemTrafficOwner) {
		t.Fatalf("system limit: %v", err)
	}
	if err := limits.RemoveUserTrafficLimit(0); !errors.Is(err, errSystemTrafficOwner) {
		t.Fatalf("system unlimit: %v", err)
	}
	if _, err := NewClearService().ClearUserTrafficRecords(0); !errors.Is(err, errSystemTrafficOwner) {
		t.Fatalf("system clear: %v", err)
	}
	if limited, err := NewThreeTierLimitService().CheckUserTrafficLimit(0); limited || err != nil {
		t.Fatalf("system user was checked: %v %v", limited, err)
	}
	if err := limits.RemoveUserTrafficLimit(7); err != nil {
		t.Fatal(err)
	}
	assertStarts := func(want ...uint) {
		t.Helper()
		var ids []uint
		if err := db.Model(&admin.Task{}).Where("task_type = ?", "start").Order("instance_id").Pluck("instance_id", &ids).Error; err != nil {
			t.Fatal(err)
		}
		if len(ids) != len(want) {
			t.Fatalf("start tasks: %v want %v", ids, want)
		}
		for i := range ids {
			if ids[i] != want[i] {
				t.Fatalf("start tasks: %v want %v", ids, want)
			}
		}
	}
	assertStarts(10)
	var count int64
	if err := db.Model(&monitoring.PmacctTrafficRecord{}).Where("instance_id = 11").Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("provision usage changed: count=%d err=%v", count, err)
	}
	if err := NewThreeTierLimitService().RecoverTrafficStoppedInstances(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertStarts(10, 11, 12)
}
