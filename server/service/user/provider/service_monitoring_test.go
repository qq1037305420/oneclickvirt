package provider

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"oneclickvirt/global"
	monitoringModel "oneclickvirt/model/monitoring"
	providerModel "oneclickvirt/model/provider"
	"oneclickvirt/service/agent"

	"go.uber.org/zap"
)

func TestPostCreateDoesNotPullTrafficForEntireAgentProvider(t *testing.T) {
	var pulls atomic.Int32
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/batch-info" {
			pulls.Add(1)
		}
		http.Error(w, "agent counters unavailable", http.StatusServiceUnavailable)
	}))
	t.Cleanup(node.Close)
	db := finalizedSSHPortDB(t)
	for _, model := range []any{&providerModel.Provider{}, &monitoringModel.AgentMonitor{}, &monitoringModel.MonitoringConfig{}, &monitoringModel.PmacctMonitor{}} {
		if err := db.AutoMigrate(model); err != nil {
			t.Fatal(err)
		}
	}
	// The new instance is unavailable for Agent registration. There is still
	// another monitored guest on this node, so the old eager provider pull
	// would contact the Agent and make this provisioning call wait for it.
	if err := db.Exec("CREATE TABLE instances (id INTEGER PRIMARY KEY, deleted_at DATETIME)").Error; err != nil {
		t.Fatal(err)
	}
	const providerID = 71
	for _, row := range []any{
		&providerModel.Provider{ID: providerID, Endpoint: "127.0.0.1", EnableTrafficControl: true, TrafficSyncMethod: "agent"},
		&monitoringModel.MonitoringConfig{
			ProviderID: providerID, MonitoringMode: "agent", AgentInstalled: true,
			AgentPort: node.Listener.Addr().(*net.TCPAddr).Port,
		},
		&monitoringModel.AgentMonitor{ProviderID: providerID, InstanceID: 11, AgentMonitorID: 12},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	prevDB, prevLog := global.APP_DB, global.APP_LOG
	global.APP_DB, global.APP_LOG = db, zap.NewNop()
	t.Cleanup(func() {
		agent.RemoveClient(providerID)
		global.APP_DB, global.APP_LOG = prevDB, prevLog
	})

	s := &Service{}
	status := s.ensurePostCreateMonitoring(context.Background(), 21, providerID, "test")
	if !status.TrafficEnabled || status.TrafficMethod != "agent" || status.PmacctExpected {
		t.Fatalf("Agent provisioning policy changed: %+v", status)
	}
	if got := pulls.Load(); got != 0 {
		t.Fatalf("instance provisioning synchronously pulled provider traffic %d time(s)", got)
	}
}
