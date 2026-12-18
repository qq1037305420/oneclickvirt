//go:build dbintegration

package dbconnect_test

import (
	"context"
	"encoding/json"
	"testing"

	"oneclickvirt/global"
	"oneclickvirt/utils"
	"oneclickvirt/utils/dbconnect"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

func TestPostgreSQLTaskLogAppendAndRecoverInvalidJSON(t *testing.T) {
	db, _, err := dbconnect.Open(context.Background(), livePostgresSettings(t), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer closePostgresDB(t, db)
	if err := db.Connection(func(conn *gorm.DB) error {
		for _, q := range []string{
			`CREATE TEMP TABLE tasks (id bigint PRIMARY KEY, progress_logs text, updated_at timestamptz, deleted_at timestamptz)`,
			`INSERT INTO tasks (id,progress_logs) VALUES (1, '[{"m":"existing"}]'), (2, '{broken'), (3,NULL)`,
		} {
			if err := conn.Exec(q).Error; err != nil {
				return err
			}
		}
		oldDB, oldLogger := global.APP_DB, global.APP_LOG
		defer func() { global.APP_DB, global.APP_LOG = oldDB, oldLogger }()
		global.APP_DB, global.APP_LOG = conn.Session(&gorm.Session{NewDB: true}), zap.NewNop()
		for id := uint(1); id <= 3; id++ {
			utils.AppendTaskLog(id, 50, "info", "first")
			utils.AppendTaskLog(id, 60, "info", "second")
			var row struct{ ProgressLogs string }
			if err := global.APP_DB.Table("tasks").Select("progress_logs").Where("id = ?", id).Take(&row).Error; err != nil {
				return err
			}
			var got []struct {
				M string `json:"m"`
			}
			wantLen := 2
			if id == 1 {
				wantLen = 3
			}
			if err := json.Unmarshal([]byte(row.ProgressLogs), &got); err != nil || len(got) != wantLen ||
				got[wantLen-2].M != "first" || got[wantLen-1].M != "second" || (id == 1 && got[0].M != "existing") {
				t.Fatalf("task %d got %q: %v", id, row.ProgressLogs, err)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
