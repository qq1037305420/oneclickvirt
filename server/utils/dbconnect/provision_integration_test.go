//go:build dbintegration

package dbconnect_test

import (
	"context"
	"errors"
	"testing"
	"time"

	provisionModel "oneclickvirt/model/provision"
	"oneclickvirt/utils/dbconnect"

	"gorm.io/gorm"
)

func TestPostgreSQLProvisionBindingAndBackfill(t *testing.T) {
	db, _, err := dbconnect.Open(context.Background(), livePostgresSettings(t), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer closePostgresDB(t, db)
	rollback := errors.New("discard fixture")
	err = db.Transaction(func(tx *gorm.DB) error {
		for _, sql := range []string{
			`CREATE TEMP TABLE tasks (id int PRIMARY KEY, provider_id int, instance_id int, task_type text,
				status text, deleted_at timestamptz, completed_at timestamptz, updated_at timestamptz)`,
			`CREATE TEMP TABLE provision_requests (id text PRIMARY KEY, task_id int, provider_id int, instance_id int, completed_at timestamptz)`,
			`INSERT INTO provision_requests (id,task_id,provider_id) VALUES ('existing',1,10),('other-node',2,10),('early',3,10),('failed',4,10)`,
			`INSERT INTO tasks (id,provider_id,instance_id,task_type,status,updated_at,deleted_at) VALUES
				(1,10,41,'create','completed',now(),now()),(2,99,44,'create','completed',now(),NULL),(4,10,45,'create','failed',now(),NULL)`,
		} {
			if err := tx.Exec(sql).Error; err != nil {
				return err
			}
		}
		if err := provisionModel.BackfillCompletedInstances(tx); err != nil {
			return err
		}
		if err := provisionModel.BindInstance(tx, "early", 3, 10, 57); err != nil {
			return err
		}
		if err := provisionModel.MarkCompleted(tx, "early", 3, 10, 57, time.Now()); err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM tasks").Error; err != nil {
			return err
		}
		var rows []provisionModel.Request
		if err := tx.Order("id").Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) != 4 || rows[0].InstanceID == nil || *rows[0].InstanceID != 57 || rows[0].CompletedAt == nil ||
			rows[1].InstanceID == nil || *rows[1].InstanceID != 41 || rows[1].CompletedAt == nil ||
			rows[2].InstanceID != nil || rows[3].InstanceID != nil {
			t.Fatalf("unexpected persisted or backfilled result: %#v", rows)
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
}
