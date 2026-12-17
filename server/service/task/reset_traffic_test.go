package task

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	adminModel "oneclickvirt/model/admin"
	monitoringModel "oneclickvirt/model/monitoring"
	providerModel "oneclickvirt/model/provider"
	"oneclickvirt/service/agent"
)

func TestResetDeletionPreflightAllowsOnlyMissingAgentCounter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(agent.BatchInfoResponse{Refreshed: true})
	}))
	defer server.Close()

	db := setupCancellationTestDB(t)
	t.Cleanup(func() { agent.RemoveClient(88) })
	if err := db.Exec("CREATE TABLE instances (id INTEGER PRIMARY KEY, provider_id INTEGER, deleted_at DATETIME)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO instances (id,provider_id) VALUES (7,88)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&providerModel.Provider{}, &monitoringModel.AgentMonitor{}, &monitoringModel.MonitoringConfig{}, &monitoringModel.PmacctMonitor{}); err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&providerModel.Provider{ID: 88, Endpoint: "127.0.0.1"},
		&monitoringModel.MonitoringConfig{ProviderID: 88, AgentPort: server.Listener.Addr().(*net.TCPAddr).Port},
		&monitoringModel.AgentMonitor{ProviderID: 88, InstanceID: 7, AgentMonitorID: 39, LastTrafficBytes: 123},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	s := newCancellationTaskService()
	run := func(ctx context.Context, want string) {
		t.Helper()
		job := adminModel.Task{TaskType: "reset", Status: mainTaskStatusRunning, TaskData: "{}"}
		if err := db.Create(&job).Error; err != nil {
			t.Fatal(err)
		}
		// No domains table: deliberately stop before touching a provider.
		if err := s.resetTask_DeleteOldInstance(ctx, &job, &ResetTaskContext{OldInstanceID: 7}); err == nil {
			t.Fatal("test fixture unexpectedly allowed provider I/O")
		}
		if err := db.First(&job, job.ID).Error; err != nil {
			t.Fatal(err)
		}
		var state struct {
			Phase string `json:"lifecyclePhase"`
		}
		if err := json.Unmarshal([]byte(job.TaskData), &state); err != nil || state.Phase != want {
			t.Fatalf("deletion phase = %q, want %q: %v", state.Phase, want, err)
		}
	}
	run(context.Background(), "delete_started")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	run(ctx, "")
	if err := db.Migrator().DropTable(&monitoringModel.PmacctMonitor{}); err != nil {
		t.Fatal(err)
	}
	run(context.Background(), "")
}
