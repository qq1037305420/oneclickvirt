//go:build dbintegration

package dbconnect_test

import (
	"context"
	"testing"

	"oneclickvirt/global"
	adminProvider "oneclickvirt/service/admin/provider"
	"oneclickvirt/service/resources"
	"oneclickvirt/utils/dbconnect"

	"gorm.io/gorm"
)

func TestPostgreSQLIPv4PoolAllocateLookupAndRelease(t *testing.T) {
	db, _, err := dbconnect.Open(context.Background(), livePostgresSettings(t), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer closePostgresDB(t, db)
	if err := db.Connection(func(conn *gorm.DB) error {
		for _, statement := range []string{
			`CREATE TEMP TABLE provider_ipv4_pools (
				id bigint PRIMARY KEY, provider_id bigint NOT NULL, address text NOT NULL,
				is_allocated boolean NOT NULL DEFAULT FALSE, instance_id bigint,
				created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(),
				deleted_at timestamptz)`,
			`INSERT INTO provider_ipv4_pools (id,provider_id,address,deleted_at) VALUES
				(1,3,'192.0.2.1',now()),(2,4,'192.0.2.2',NULL),(3,3,'192.0.2.3',NULL)`,
		} {
			if err := conn.Exec(statement).Error; err != nil {
				return err
			}
		}
		prevDB := global.APP_DB
		defer func() { global.APP_DB = prevDB }()
		global.APP_DB = conn.Session(&gorm.Session{NewDB: true})
		svc := adminProvider.NewIPv4PoolService()
		if got, err := svc.AllocateIPv4Address(3, 41); err != nil || got != "192.0.2.3" {
			t.Fatalf("allocate = %q, %v", got, err)
		}
		if got, err := svc.GetAllocatedAddress(41); err != nil || got != "192.0.2.3" {
			t.Fatalf("lookup = %q, %v", got, err)
		}
		if _, err := resources.AllocateIPv4Address(global.APP_DB, 3, 42); err == nil {
			t.Fatal("expected exhaustion while only usable address is held")
		}
		if err := svc.ReleaseIPv4(41); err != nil {
			t.Fatal(err)
		}
		if got, err := svc.GetAllocatedAddress(41); err != nil || got != "" {
			t.Fatalf("lookup after release = %q, %v", got, err)
		}
		if got, err := resources.AllocateIPv4Address(global.APP_DB, 3, 42); err != nil || got != "192.0.2.3" {
			t.Fatalf("provision reallocation = %q, %v", got, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
