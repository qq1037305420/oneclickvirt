//go:build dbintegration

package dbconnect_test

import (
	"context"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"

	"oneclickvirt/model/config"
	"oneclickvirt/utils/dbcompat"
	"oneclickvirt/utils/dbconnect"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func livePostgresSettings(t *testing.T) config.MysqlConfig {
	t.Helper()
	address := os.Getenv("OCV_TEST_POSTGRES_ADDR")
	if address == "" {
		t.Fatal("dbintegration requires OCV_TEST_POSTGRES_ADDR and a disposable PostgreSQL database")
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		t.Fatal("refusing a non-loopback PostgreSQL fixture")
	}
	if _, err := strconv.Atoi(port); err != nil {
		t.Fatal(err)
	}
	return config.MysqlConfig{
		Type: "postgres", Path: host, Port: port,
		Dbname: "ocv_dbcompat", Username: "postgres",
		Password:   os.Getenv("OCV_TEST_POSTGRES_PASSWORD"),
		Config:     dbconnect.DefaultPostgresParams,
		AutoCreate: true, MaxIdleConns: 3, MaxOpenConns: 7, MaxLifetime: 73,
	}
}

func closePostgresDB(t *testing.T, db *gorm.DB) {
	t.Helper()
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.Close(); err != nil {
		t.Fatal(err)
	}
}

type postgresLongTextProbe struct {
	ID      uint   `gorm:"primaryKey"`
	Content string `gorm:"type:longtext"`
}

func (postgresLongTextProbe) TableName() string {
	return "compatibility_longtext_probe"
}

func TestPostgreSQLConnectionAndDialectUpsert(t *testing.T) {
	cfg := livePostgresSettings(t)
	db, info, err := dbconnect.Open(context.Background(), cfg, &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closePostgresDB(t, db)

	if info.Type != "postgres" || !strings.Contains(strings.ToLower(info.Version), "postgresql") {
		t.Fatalf("unexpected detected database: %#v", info)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if pool.Stats().MaxOpenConnections != 7 {
		t.Fatal("PostgreSQL connection pool tuning was overwritten")
	}

	if err := db.AutoMigrate(&postgresLongTextProbe{}); err != nil {
		t.Fatalf("PostgreSQL LONGTEXT model migration failed: %v", err)
	}
	var migratedType string
	if err := db.Raw(`
		SELECT data_type FROM information_schema.columns
		WHERE table_schema = current_schema()
		  AND table_name = ?
		  AND column_name = 'content'
	`, "compatibility_longtext_probe").Scan(&migratedType).Error; err != nil {
		t.Fatal(err)
	}
	if migratedType != "text" {
		t.Fatalf("PostgreSQL longtext mapping = %q, want text", migratedType)
	}
	if err := db.Migrator().DropTable(&postgresLongTextProbe{}); err != nil {
		t.Fatal(err)
	}

	if err := db.Exec("DROP TABLE IF EXISTS compatibility_probe").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE compatibility_probe (id INTEGER PRIMARY KEY, n INTEGER NOT NULL)").Error; err != nil {
		t.Fatal(err)
	}
	oldSQL := "INSERT INTO compatibility_probe (id, n) VALUES (1, 1) ON DUPLICATE KEY UPDATE n = VALUES(n)"
	rowAliasSQL := "INSERT INTO compatibility_probe (id, n) VALUES (1, 1) AS _new_row ON DUPLICATE KEY UPDATE n = _new_row.n"
	if err := dbcompat.Exec(db, oldSQL, rowAliasSQL).Error; err != nil {
		t.Fatalf("PostgreSQL upsert translation failed: %v", err)
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		return dbcompat.Exec(tx,
			"INSERT INTO compatibility_probe (id, n) VALUES (1, 2) ON DUPLICATE KEY UPDATE n = VALUES(n)",
			"INSERT INTO compatibility_probe (id, n) VALUES (1, 2) AS _new_row ON DUPLICATE KEY UPDATE n = _new_row.n",
		).Error
	}); err != nil {
		t.Fatalf("PostgreSQL transaction upsert failed: %v", err)
	}

	var value int
	if err := db.Raw("SELECT n FROM compatibility_probe WHERE id = ?", 1).Scan(&value).Error; err != nil {
		t.Fatal(err)
	}
	if value != 2 {
		t.Fatalf("upsert value = %d, want 2", value)
	}
	if err := db.Exec("DROP TABLE compatibility_probe").Error; err != nil {
		t.Fatal(err)
	}

	if err := db.Exec(`
		CREATE TABLE compatibility_probe (
			tenant_id INTEGER NOT NULL,
			period_id INTEGER NOT NULL,
			n INTEGER NOT NULL,
			CONSTRAINT uq_compatibility_probe_period UNIQUE (tenant_id, period_id)
		)
	`).Error; err != nil {
		t.Fatal(err)
	}
	compositeValuesSQL := `INSERT INTO compatibility_probe (tenant_id, period_id, n)
		VALUES (3, 8, 1)
		ON DUPLICATE KEY UPDATE n = VALUES(n)`
	compositeAliasSQL := `INSERT INTO compatibility_probe (tenant_id, period_id, n)
		VALUES (3, 8, 1) AS _new_row
		ON DUPLICATE KEY UPDATE n = _new_row.n`
	if err := dbcompat.Exec(db, compositeValuesSQL, compositeAliasSQL).Error; err != nil {
		t.Fatalf("PostgreSQL composite-key VALUES upsert translation failed: %v", err)
	}
	selectAliasValuesSQL := `INSERT INTO compatibility_probe (tenant_id, period_id, n)
		SELECT tenant_id, period_id, n
		FROM (SELECT 3 AS tenant_id, 8 AS period_id, 2 AS n) AS _src
		ON DUPLICATE KEY UPDATE n = VALUES(n)`
	selectAliasRowSQL := `INSERT INTO compatibility_probe (tenant_id, period_id, n)
		SELECT tenant_id, period_id, n
		FROM (SELECT 3 AS tenant_id, 8 AS period_id, 2 AS n) AS _src
		ON DUPLICATE KEY UPDATE n = _src.n`
	if err := dbcompat.Exec(db, selectAliasValuesSQL, selectAliasRowSQL).Error; err != nil {
		t.Fatalf("PostgreSQL SELECT/alias upsert translation failed: %v", err)
	}
	value = 0
	if err := db.Raw("SELECT n FROM compatibility_probe WHERE tenant_id = ? AND period_id = ?", 3, 8).Scan(&value).Error; err != nil {
		t.Fatal(err)
	}
	if value != 2 {
		t.Fatalf("composite-key upsert value = %d, want 2", value)
	}
	if err := db.Exec("DROP TABLE compatibility_probe").Error; err != nil {
		t.Fatal(err)
	}
}

func TestPostgreSQLImportSavepointKeepsGoodInstances(t *testing.T) {
	ctx := context.Background()
	db, _, err := dbconnect.Open(ctx, livePostgresSettings(t), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closePostgresDB(t, db)

	err = db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("CREATE TEMP TABLE ocv_import_probe (id integer PRIMARY KEY, name text NOT NULL) ON COMMIT DROP").Error; err != nil {
			return err
		}
		if err := tx.Exec("INSERT INTO ocv_import_probe VALUES (1, 'first-instance')").Error; err != nil {
			return err
		}
		const savepoint = "instance_import_1"
		if err := tx.SavePoint(savepoint).Error; err != nil {
			return err
		}
		// Simulate an instance and its auxiliary data: after the instance row
		// is written, an auxiliary uniqueness violation aborts this item.
		if err := tx.Exec("INSERT INTO ocv_import_probe VALUES (2, 'failed-instance')").Error; err != nil {
			return err
		}
		if err := tx.Exec("INSERT INTO ocv_import_probe VALUES (1, 'conflicting-auxiliary-row')").Error; err == nil {
			t.Fatal("expected PostgreSQL to abort the current savepoint")
		}
		if err := tx.RollbackTo(savepoint).Error; err != nil {
			return err
		}
		if err := tx.SavePoint("instance_import_2").Error; err != nil {
			return err
		}
		if err := tx.Exec("INSERT INTO ocv_import_probe VALUES (3, 'last-instance')").Error; err != nil {
			return err
		}
		var ids []int
		if err := tx.Table("ocv_import_probe").Order("id").Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) != 2 || ids[0] != 1 || ids[1] != 3 {
			t.Fatalf("savepoint did not preserve the successful instances: %v", ids)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("PostgreSQL import savepoint workflow: %v", err)
	}
}
