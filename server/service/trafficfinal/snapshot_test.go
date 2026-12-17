package trafficfinal

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"oneclickvirt/global"
	monitoringModel "oneclickvirt/model/monitoring"
	providerModel "oneclickvirt/model/provider"
	"oneclickvirt/service/agent"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestDeleteSnapshotAllowsMissingAgentCounterOnly(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req agent.BatchInfoRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !req.Refresh ||
			len(req.IDs) != 1 || req.IDs[0] != 39 || r.URL.Path != "/api/v1/batch-info" {
			t.Errorf("unexpected final Agent request: %s, %+v, %v", r.URL.Path, req, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(agent.BatchInfoResponse{Refreshed: true})
	}))
	defer server.Close()
	port := server.Listener.Addr().(*net.TCPAddr).Port
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sql, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sql.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sql.Close() })
	// Production uses table-local index names, unlike SQLite.
	if err := db.Exec(`CREATE TABLE instances (id INTEGER PRIMARY KEY, provider_id INTEGER, deleted_at DATETIME)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO instances (id, provider_id) VALUES (7, 8)").Error; err != nil {
		t.Fatal(err)
	}
	for _, model := range []any{&providerModel.Provider{}, &monitoringModel.AgentMonitor{}, &monitoringModel.MonitoringConfig{}, &monitoringModel.PmacctMonitor{}} {
		if err := db.AutoMigrate(model); err != nil {
			t.Fatal(err)
		}
	}
	for _, row := range []any{
		&providerModel.Provider{ID: 8, Endpoint: "127.0.0.1"},
		&monitoringModel.MonitoringConfig{ProviderID: 8, AgentPort: port},
		&monitoringModel.AgentMonitor{ProviderID: 8, InstanceID: 7, AgentMonitorID: 39, LastTrafficBytes: 123},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	previous := global.APP_DB
	global.APP_DB = db
	t.Cleanup(func() { global.APP_DB = previous; agent.RemoveClient(8) })

	if err := Collect(context.Background(), 7); !errors.Is(err, agent.ErrFinalTrafficCounterMissing) {
		t.Fatalf("strict snapshot should report the missing counter: %v", err)
	}
	if err := CollectForDeletion(context.Background(), 7); err != nil {
		t.Fatalf("missing Agent counter blocked deletion: %v", err)
	}
	var monitor monitoringModel.AgentMonitor
	if err := db.Where("instance_id = ?", 7).First(&monitor).Error; err != nil || monitor.LastTrafficBytes != 123 {
		t.Fatalf("existing monitor changed: %+v, %v", monitor, err)
	}
	if err := db.Migrator().DropTable(&monitoringModel.PmacctMonitor{}); err != nil {
		t.Fatal(err)
	}
	if err := CollectForDeletion(context.Background(), 7); err == nil || errors.Is(err, agent.ErrFinalTrafficCounterMissing) {
		t.Fatalf("missing Agent counter hid the pmacct error: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := CollectForDeletion(ctx, 7); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation was ignored: %v", err)
	}
}
