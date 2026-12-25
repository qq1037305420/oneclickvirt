package provision

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"oneclickvirt/global"
	"oneclickvirt/model/monitoring"
	trafficService "oneclickvirt/service/traffic"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	adminModel "oneclickvirt/model/admin"
	providerModel "oneclickvirt/model/provider"
	provisionModel "oneclickvirt/model/provision"
	"oneclickvirt/service/admin/instance"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func fixture(t *testing.T) (*Service, Input, Actor, *atomic.Int32) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:provision-"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&providerModel.Provider{}, &adminModel.Task{}, &provisionModel.Request{}); err != nil {
		t.Fatal(err)
	}
	// The full Provider and Instance models both declare legacy index
	// names that SQLite (unlike PostgreSQL/MySQL) makes database-global.
	if err := db.Exec(`CREATE TABLE instances (
		id integer primary key, provider_id integer, name text, status text,
		public_ip text, private_ip text, public_ipv6 text, ipv6_address text, network_type text, ssh_host text,
		ssh_port integer, username text, password text, is_manual_expiry boolean,
		expires_at datetime, deleted_at datetime, updated_at datetime,
		max_traffic integer DEFAULT 0, desired_state text, traffic_stopped boolean DEFAULT false,
		traffic_stopped_at datetime, traffic_limited boolean DEFAULT false, traffic_limit_reason text DEFAULT ''
	)`).Error; err != nil {
		t.Fatal(err)
	}

	node := providerModel.Provider{Name: "node", Type: "docker", OwnerAdminID: 10}
	if err := db.Create(&node).Error; err != nil {
		t.Fatal(err)
	}
	notifications := new(atomic.Int32)
	s := &Service{
		db: db,
		prepare: func(req adminModel.CreateInstanceRequest, owner uint) (*instance.PreparedCreate, error) {
			return &instance.PreparedCreate{ProviderID: req.ProviderID, Task: adminModel.CreateInstanceTaskRequest{
				Name: req.Name, AdminDirect: true, Image: req.Image, ProviderId: req.ProviderID,
			}, Timeout: 60}, nil
		},
		enqueue: func(tx *gorm.DB, providerID uint, raw string, timeout int) (*adminModel.Task, error) {
			job := &adminModel.Task{ProviderID: &providerID, TaskType: "create", Status: "pending", TaskData: raw}
			return job, tx.Create(job).Error
		},
		notify: func() { notifications.Add(1) },
	}
	return s, Input{ExternalRef: "mofang:3:841", Name: "dev-841", ProviderID: node.ID, Image: "debian:12",
		CPU: 2, Memory: 1024, Disk: 10, InstanceType: "container"}, Actor{OperatorID: 10, ProviderOwnerID: 10}, notifications
}

func TestSubmitIsAtomicAndIdempotent(t *testing.T) {
	ctx := context.Background()
	s, in, actor, notified := fixture(t)
	type completion struct {
		result  Result
		created bool
		err     error
	}
	var wg sync.WaitGroup
	replies := make(chan completion, 8)
	for range 8 {
		wg.Go(func() {
			result, created, err := s.Submit(ctx, actor, in, "billing-retry")
			replies <- completion{result, created, err}
		})
	}
	wg.Wait()
	close(replies)
	var id string
	var taskID uint
	var created int
	for reply := range replies {
		if reply.err != nil {
			t.Fatal(reply.err)
		}
		if id == "" {
			id, taskID = reply.result.ProvisionID, reply.result.TaskID
		}
		if id != reply.result.ProvisionID || taskID != reply.result.TaskID || reply.result.Status != "queued" {
			t.Fatalf("unexpected replay: %#v", reply.result)
		}
		if reply.created {
			created++
		}
	}
	if id == "" || taskID == 0 || created != 1 || notified.Load() != 1 {
		t.Fatalf("expected exactly one admitted task: id=%q task=%d created=%d notified=%d", id, taskID, created, notified.Load())
	}
	var work adminModel.Task
	if err := s.db.First(&work, taskID).Error; err != nil {
		t.Fatal(err)
	}
	var payload adminModel.CreateInstanceTaskRequest
	if err := json.Unmarshal([]byte(work.TaskData), &payload); err != nil || payload.ProvisionExpiresAt == nil || payload.ProvisionID != id {
		t.Fatalf("billing identity or manual expiry was not recorded: %v", err)
	}
	altered := in
	altered.CPU++
	if _, _, err := s.Submit(ctx, actor, altered, "billing-retry"); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed request: %v", err)
	}
	if _, _, err := s.Submit(ctx, actor, in, "different-key"); !errors.Is(err, ErrConflict) {
		t.Fatalf("external reference reused under different key: %v", err)
	}
	altered = in
	altered.ExternalRef += ":different"
	if _, _, err := s.Submit(ctx, actor, altered, "billing-retry"); !errors.Is(err, ErrConflict) {
		t.Fatalf("key reused under different external reference: %v", err)
	}
	ref, err := s.ByExternalRef(ctx, actor, in.ExternalRef)
	if err != nil || ref.ProvisionID != id {
		t.Fatalf("lookup by host reference = %#v, %v", ref, err)
	}
	for _, other := range []Actor{{OperatorID: 11}, {OperatorID: 10, ProviderOwnerID: 11}} {
		if _, err := s.Get(ctx, other, id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("lookup escaped caller/node scope: %v", err)
		}
	}
}

func TestQueueFailureRollsBackBothRecords(t *testing.T) {
	ctx := context.Background()
	s, in, actor, notified := fixture(t)
	okEnqueue := s.enqueue
	s.enqueue = func(tx *gorm.DB, providerID uint, raw string, timeout int) (*adminModel.Task, error) {
		job, err := okEnqueue(tx, providerID, raw, timeout)
		if err != nil {
			return nil, err
		}
		return job, fmt.Errorf("test queue not available")
	}
	if _, _, err := s.Submit(ctx, actor, in, ""); !errors.Is(err, ErrQueue) {
		t.Fatalf("expected queue error: %v", err)
	}
	for _, model := range []any{&adminModel.Task{}, &provisionModel.Request{}} {
		var count int64
		if err := s.db.Model(model).Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("%T count=%d error=%v", model, count, err)
		}
	}
	s.enqueue = okEnqueue
	_, created, err := s.Submit(ctx, actor, in, "")
	if err != nil || !created || notified.Load() != 1 {
		t.Fatalf("retry failed: created=%v notifications=%d err=%v", created, notified.Load(), err)
	}
}

func TestStatusReturnsOnlyFinalRedactedResult(t *testing.T) {
	ctx := context.Background()
	s, in, actor, _ := fixture(t)
	req, _, err := s.Submit(ctx, actor, in, "")
	if err != nil {
		t.Fatal(err)
	}
	vm := providerModel.Instance{ID: 1, Name: "renamed-instance", ProviderID: in.ProviderID, Status: "running",
		PublicIP: "192.0.2.11", SSHPort: 2222, Username: "root", Password: "never-return-this-secret",
		IsManualExpiry: true}
	if err := s.db.Table("instances").Create(map[string]any{
		"id": vm.ID, "provider_id": vm.ProviderID, "name": vm.Name, "status": vm.Status,
		"public_ip": vm.PublicIP, "ssh_port": vm.SSHPort, "username": vm.Username,
		"password": vm.Password, "is_manual_expiry": vm.IsManualExpiry,
	}).Error; err != nil {
		t.Fatal(err)
	}
	finish := time.Now().UTC()
	for _, tc := range []struct {
		raw, status, code string
		finalResult       bool
	}{
		{"running", "running", "", false},
		{"failed", "failed", "PROVISION_FAILED", false},
		{"timeout", "failed", "PROVISION_TIMEOUT", false},
		{"cancelled", "cancelled", "PROVISION_CANCELLED", false},
		{"completed", "succeeded", "", true},
	} {
		if err := s.db.Model(&adminModel.Task{}).Where("id = ?", req.TaskID).
			Updates(map[string]any{"status": tc.raw, "instance_id": vm.ID, "completed_at": finish, "error_message": "never-return-task-secrets"}).Error; err != nil {
			t.Fatal(err)
		}
		got, err := s.Get(ctx, actor, req.ProvisionID)
		if err != nil || got.Status != tc.status {
			t.Fatalf("status %s = %#v, %v", tc.raw, got, err)
		}
		if tc.code != "" && (got.Error == nil || got.Error.Code != tc.code) {
			t.Fatalf("error not classified: %#v", got)
		}
		if tc.finalResult {
			if got.InstanceID == nil || *got.InstanceID != vm.ID || got.Instance == nil ||
				got.Instance.Name != vm.Name || got.Instance.SSHPort != 2222 || !got.Instance.IsManualExpiry {
				t.Fatalf("missing synchronized instance data: %#v", got)
			}
		} else if got.InstanceID == nil || *got.InstanceID != vm.ID || got.Instance != nil {
			t.Fatal("early ID should be visible without publishing live instance details")
		}
		raw, _ := json.Marshal(got)
		if strings.Contains(string(raw), "never-return") {
			t.Fatal("a secret escaped the public response")
		}
	}
	if err := s.db.Delete(&vm).Error; err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, actor, req.ProvisionID)
	if err != nil || got.Status != "succeeded" || got.InstanceID == nil || got.Instance != nil {
		t.Fatalf("later instance deletion must not invalidate original success: %#v, %v", got, err)
	}
	if err := s.db.Delete(&adminModel.Task{}, req.TaskID).Error; err != nil {
		t.Fatal(err)
	}
	got, err = s.Get(ctx, actor, req.ProvisionID)
	if err != nil || got.Status != "unknown" || got.Error == nil || got.Error.Code != "TASK_UNAVAILABLE" {
		t.Fatalf("missing task must not become a failed or new order: %#v, %v", got, err)
	}
}

func TestProvisionInstanceSurvivesTaskDeletion(t *testing.T) {
	ctx := context.Background()
	s, input, actor, _ := fixture(t)
	admitted, _, err := s.Submit(ctx, actor, input, "")
	if err != nil || admitted.InstanceID != nil {
		t.Fatalf("initial response: %#v, %v", admitted, err)
	}
	const vmID = uint(42)
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("INSERT INTO instances (id, provider_id, name, status, password) VALUES (?, ?, 'vm', 'creating', 'secret')", vmID, input.ProviderID).Error; err != nil {
			return err
		}
		return provisionModel.BindInstance(tx, admitted.ProvisionID, admitted.TaskID, input.ProviderID, vmID)
	}); err != nil {
		t.Fatal(err)
	}
	if err := provisionModel.BindInstance(s.db, admitted.ProvisionID, admitted.TaskID, input.ProviderID, 99); err == nil {
		t.Fatal("an existing instance binding was replaced")
	}
	pending, err := s.ByExternalRef(ctx, actor, input.ExternalRef)
	if err != nil || pending.Status != "queued" || pending.InstanceID == nil || *pending.InstanceID != vmID || pending.Instance != nil {
		t.Fatalf("expected early ID without live details: %#v, %v", pending, err)
	}
	if _, err := s.readyInstance(ctx, actor, admitted.ProvisionID); !errors.Is(err, ErrInstanceNotReady) {
		t.Fatalf("early ID permitted an instance operation: %v", err)
	}
	if err := s.db.Unscoped().Delete(&adminModel.Task{}, admitted.TaskID).Error; err != nil {
		t.Fatal(err)
	}
	unfinished, _, err := s.Submit(ctx, actor, input, "")
	if err != nil || unfinished.Status != "unknown" || unfinished.InstanceID == nil || *unfinished.InstanceID != vmID ||
		unfinished.Instance != nil || unfinished.Error == nil || unfinished.Error.Code != "TASK_UNAVAILABLE" {
		t.Fatalf("missing unfinished task falsely marked ready or lost its ID: %#v, %v", unfinished, err)
	}
	// Simulate the atomic completion snapshot before deletion using the same helper
	// that the worker calls; worker-level tests cover the atomic transition itself.
	if err := s.db.Exec("UPDATE instances SET status = 'running' WHERE id = ?", vmID).Error; err != nil {
		t.Fatal(err)
	}
	if err := provisionModel.MarkCompleted(s.db, admitted.ProvisionID, admitted.TaskID, input.ProviderID, vmID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	done, created, err := s.Submit(ctx, actor, input, "")
	if err != nil || created || done.Status != "succeeded" || done.Instance == nil || done.Instance.ID != vmID {
		t.Fatalf("missing task lost successful order or re-enqueued it: %#v, %v", done, err)
	}
	if _, err := s.Get(ctx, Actor{OperatorID: actor.OperatorID + 1}, admitted.ProvisionID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("new durable lookup escaped operator scope: %v", err)
	}
	if err := s.db.Unscoped().Delete(&providerModel.Instance{ID: vmID}).Error; err != nil {
		t.Fatal(err)
	}
	done, err = s.Get(ctx, actor, admitted.ProvisionID)
	if err != nil || done.Status != "succeeded" || done.InstanceID == nil || *done.InstanceID != vmID || done.Instance != nil {
		t.Fatalf("instance deletion invalidated durable original result: %#v, %v", done, err)
	}
}

func TestInstanceTrafficUsesProviderCycleWithoutUser(t *testing.T) {
	ctx := context.Background()
	s, in, actor, _ := fixture(t)
	oldDB := global.APP_DB
	global.APP_DB = s.db
	t.Cleanup(func() { global.APP_DB = oldDB })
	in.TrafficLimitMB = 4
	if _, _, err := s.Submit(ctx, actor, in, ""); !errors.Is(err, ErrMeteringDisabled) {
		t.Fatalf("nonzero quota on a disabled node: %v", err)
	}
	day := 10
	if err := s.db.Model(&providerModel.Provider{}).Where("id = ?", in.ProviderID).Updates(map[string]any{
		"enable_traffic_control": true, "traffic_count_mode": "out", "traffic_multiplier": 2, "traffic_reset_day": day,
	}).Error; err != nil {
		t.Fatal(err)
	}
	result, created, err := s.Submit(ctx, actor, in, "")
	if err != nil || !created {
		t.Fatalf("submit: %v %v", created, err)
	}
	if _, err = s.GetTraffic(ctx, actor, result.ProvisionID); !errors.Is(err, ErrInstanceNotReady) {
		t.Fatal(err)
	}
	var task adminModel.Task
	if err := s.db.Take(&task, result.TaskID).Error; err != nil {
		t.Fatal(err)
	}
	var args adminModel.CreateInstanceTaskRequest
	if err := json.Unmarshal([]byte(task.TaskData), &args); err != nil || args.ProvisionTrafficLimitMB != 4 {
		t.Fatalf("quota missing from worker payload: %#v %v", args, err)
	}
	if err := s.db.Exec("INSERT INTO instances (id, provider_id, name, status, max_traffic, traffic_stopped) VALUES (42, ?, 'dev-841', 'stopped', ?, ?)",
		in.ProviderID, args.ProvisionTrafficLimitMB, true).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Model(&task).Updates(map[string]any{"instance_id": 42, "status": "completed"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.AutoMigrate(&monitoring.PmacctTrafficRecord{}); err != nil {
		t.Fatal(err)
	}
	start, end := trafficService.CurrentTrafficWindow(&day, time.Now())
	for i, item := range []struct {
		at time.Time
		tx int64
	}{{start.Add(-time.Second), 7 << 20}, {start.Add(time.Second), 10 << 20}} {
		row := monitoring.PmacctTrafficRecord{InstanceID: 42, ProviderID: in.ProviderID, UserID: 0,
			Timestamp: item.at, RxBytes: int64(i) * 100 << 20, TxBytes: item.tx, ProviderType: "docker"}
		if err := s.db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	stats, err := s.GetTraffic(ctx, actor, result.ProvisionID)
	if err != nil || stats.LimitMB != 4 || stats.UsedMB == nil || *stats.UsedMB != 6 ||
		!stats.OverQuota || stats.RemainingMB == nil || *stats.RemainingMB != 0 || !stats.ResetsAt.Equal(end) {
		t.Fatalf("wrong cycle/usage: %#v %v", stats, err)
	}
	if err := s.SetTrafficLimit(ctx, Actor{OperatorID: 99}, result.ProvisionID, 0); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := s.SetTrafficLimit(ctx, actor, result.ProvisionID, 0); err != nil {
		t.Fatal(err)
	}
	stats, err = s.GetTraffic(ctx, actor, result.ProvisionID)
	if err != nil || stats.LimitMB != 0 || stats.RemainingMB != nil || stats.OverQuota {
		t.Fatalf("expected unlimited: %#v %v", stats, err)
	}
	if ok, err := s.KeepStopped(ctx, actor, result.ProvisionID); !ok || err != nil {
		t.Fatalf("keep stopped: %v %v", ok, err)
	}
	var vm providerModel.Instance
	if err := s.db.Select("id", "status", "desired_state", "traffic_stopped").Take(&vm, 42).Error; err != nil {
		t.Fatal(err)
	}
	if vm.TrafficStopped || vm.DesiredState != providerModel.InstanceDesiredStateStopped {
		t.Fatalf("would auto resume: %#v", vm)
	}
}

func TestRenderNATPublicIPUsesSSHAddressWithoutChangingListener(t *testing.T) {
	s, in, _, _ := fixture(t)
	if err := s.db.Model(&providerModel.Provider{}).Where("id = ?", in.ProviderID).
		Updates(map[string]any{"endpoint": "198.51.100.42", "port_ip": "10.0.76.15", "network_type": "nat_ipv4"}).Error; err != nil {
		t.Fatal(err)
	}
	id := uint(71)
	if err := s.db.Table("instances").Create(map[string]any{
		"id": id, "provider_id": in.ProviderID, "name": "nat-71", "status": "running",
		"public_ip": "10.0.76.15", "private_ip": "10.54.82.135", "ssh_host": "198.51.100.43", "ssh_port": 10012, "network_type": "nat_ipv4",
	}).Error; err != nil {
		t.Fatal(err)
	}
	got, err := renderInstance(s.db, in.ProviderID, Result{InstanceID: &id})
	if err != nil || got.Instance == nil || got.Instance.PublicIP != "198.51.100.43" || got.Instance.SSHPort != 10012 {
		t.Fatalf("bad NAT response: %#v, %v", got.Instance, err)
	}
	var vm providerModel.Instance
	if err := s.db.Select("id", "public_ip").Take(&vm, id).Error; err != nil || vm.PublicIP != "10.0.76.15" {
		t.Fatalf("stored listener changed: %#v, %v", vm.PublicIP, err)
	}
	// Existing instances can have a stale private IP even when both
	// provider addresses are the same public IPv4.
	if err := s.db.Model(&providerModel.Provider{}).Where("id = ?", in.ProviderID).
		Update("port_ip", "198.51.100.42").Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Table("instances").Where("id = ?", id).Update("ssh_host", "").Error; err != nil {
		t.Fatal(err)
	}
	got, err = renderInstance(s.db, in.ProviderID, Result{InstanceID: &id})
	if err != nil || got.Instance == nil || got.Instance.PublicIP != "198.51.100.42" || got.Instance.SSHPort != 10012 {
		t.Fatalf("same public SSH and port IP: %#v, %v", got.Instance, err)
	}
	if err := s.db.Select("id", "public_ip").Take(&vm, id).Error; err != nil || vm.PublicIP != "10.0.76.15" {
		t.Fatalf("stored listener changed on rendering: %#v, %v", vm.PublicIP, err)
	}
}
