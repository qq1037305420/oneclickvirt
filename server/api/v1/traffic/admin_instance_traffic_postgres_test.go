//go:build dbintegration

package traffic

import (
	"context"
	"net"
	"os"
	"testing"

	"oneclickvirt/model/config"
	"oneclickvirt/utils/dbconnect"

	"gorm.io/gorm"
)

func TestPostgreSQLAdminInstanceTraffic(t *testing.T) {
	host, port, err := net.SplitHostPort(os.Getenv("OCV_TEST_POSTGRES_ADDR"))
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
		t.Fatal("a disposable loopback PostgreSQL fixture is required")
	}
	db, _, err := dbconnect.Open(context.Background(), config.MysqlConfig{
		Type: "postgres", Path: host, Port: port, Dbname: "ocv_dbcompat",
		Username: "postgres", Password: os.Getenv("OCV_TEST_POSTGRES_PASSWORD"),
		Config: dbconnect.DefaultPostgresParams, AutoCreate: true,
	}, &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })

	// Run the actual handler against the model schema, isolated from other
	// packages and rolled back even if an assertion fails.
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	t.Cleanup(func() { _ = tx.Rollback().Error })
	for _, query := range []string{
		`CREATE SCHEMA ocv_traffic_list_test`,
		`SET LOCAL search_path TO ocv_traffic_list_test`,
	} {
		if err := tx.Exec(query).Error; err != nil {
			t.Fatal(err)
		}
	}
	testAdminInstanceTraffic(t, tx)
}
