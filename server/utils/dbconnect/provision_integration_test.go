//go:build dbintegration

package dbconnect_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
	"time"

	"oneclickvirt/global"
	provisionModel "oneclickvirt/model/provision"
	provisionService "oneclickvirt/service/provision"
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

func TestPostgreSQLProvisionDomainLookupAfterMigration(t *testing.T) {
	db, _, err := dbconnect.Open(context.Background(), livePostgresSettings(t), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer closePostgresDB(t, db)
	if err := db.Connection(func(conn *gorm.DB) error {
		for _, statement := range []string{
			`CREATE TEMP TABLE providers (id bigint PRIMARY KEY, owner_admin_id bigint, deleted_at timestamptz)`,
			`CREATE TEMP TABLE instances (id bigint PRIMARY KEY, name text, provider_id bigint, deleted_at timestamptz)`,
			`CREATE TEMP TABLE tasks (id bigint PRIMARY KEY, provider_id bigint, instance_id bigint, task_type text,
				status text, progress bigint, deleted_at timestamptz, completed_at timestamptz, task_data text)`,
			`CREATE TEMP TABLE provision_requests (id text PRIMARY KEY, operator_id bigint, task_id bigint,
				provider_id bigint, instance_id bigint, completed_at timestamptz)`,
			`INSERT INTO providers (id, owner_admin_id) VALUES (10,9)`,
			`INSERT INTO tasks (id,provider_id,task_type,status,progress) VALUES (1,10,'create','pending',0)`,
			`INSERT INTO provision_requests (id,operator_id,task_id,provider_id) VALUES ('queued',7,1,10)`,
		} {
			if err := conn.Exec(statement).Error; err != nil {
				return err
			}
		}
		if err := conn.Migrator().AddColumn(&provisionModel.Request{}, "DomainHash"); err != nil {
			return err
		}
		digest := fmt.Sprintf("%x", sha256.Sum256([]byte("dev-42")))
		if err := conn.Exec("UPDATE provision_requests SET domain_hash = ? WHERE id = 'queued'", digest).Error; err != nil {
			return err
		}
		previous := global.APP_DB
		global.APP_DB = conn
		defer func() { global.APP_DB = previous }()
		actor := provisionService.Actor{OperatorID: 7, ProviderOwnerID: 9, BoundProviderID: 10}
		out, err := provisionService.LookupDomain(context.Background(), actor, 10, "dev-42")
		if err != nil || out.Domain != "dev-42" || out.Status != "queued" || out.ProvisionID != "queued" || out.InstanceID != nil {
			t.Fatalf("domain lookup after PostgreSQL migration: %+v, %v", out, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
