//go:build dbintegration

package agent

import (
	"context"
	"net"
	"os"
	"testing"
	"time"

	"oneclickvirt/model/config"
	monitoring "oneclickvirt/model/monitoring"
	"oneclickvirt/utils/dbconnect"

	"gorm.io/gorm"
)

func TestPostgreSQLAgentTrafficAddsDeltasOnConflict(t *testing.T) {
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
	defer pool.Close()
	err = db.Connection(func(conn *gorm.DB) error {
		if err := conn.Exec(`CREATE TEMP TABLE instance_traffic_histories (
			instance_id bigint NOT NULL, provider_id bigint NOT NULL, user_id bigint NOT NULL,
			traffic_in double precision, traffic_out double precision, total_used double precision,
			year int, month int, day int, hour int,
			record_time timestamptz, created_at timestamptz, updated_at timestamptz,
			UNIQUE (instance_id,year,month,day,hour))`).Error; err != nil {
			return err
		}
		conn = conn.Session(&gorm.Session{NewDB: true})
		now := time.Now().UTC()
		item := trafficSyncItem{monitor: &monitoring.AgentMonitor{InstanceID: 7, ProviderID: 3, UserID: 2}, rxMB: 11, txMB: 7}
		for _, bump := range [][2]float64{{11, 7}, {3, 2}} {
			item.rxMB, item.txMB = bump[0], bump[1]
			if err := upsertInstanceTrafficHistoriesBatch(conn, []trafficSyncItem{item}, 2026, 12, 18, 1, now); err != nil {
				return err
			}
		}
		var got struct{ TrafficIn, TrafficOut, TotalUsed float64 }
		if err := conn.Raw("SELECT traffic_in, traffic_out, total_used FROM instance_traffic_histories WHERE instance_id = 7").Scan(&got).Error; err != nil {
			return err
		}
		if got.TrafficIn != 14 || got.TrafficOut != 9 || got.TotalUsed != 23 {
			t.Fatalf("wrong accumulated counters: %+v", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
