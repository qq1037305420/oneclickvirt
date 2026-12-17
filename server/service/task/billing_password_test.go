package task

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	adminModel "oneclickvirt/model/admin"
	providerModel "oneclickvirt/model/provider"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestBillingPasswordUsesExistingInstanceAndConfirmsBeforeSaving(t *testing.T) {
	t.Setenv("JWT_SIGNING_KEY", "synthetic-test-only-key")
	db, err := gorm.Open(sqlite.Open("file:billing-password?mode=memory&cache=shared"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.AutoMigrate(&adminModel.Task{}, &adminModel.SystemConfig{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE instances (id integer primary key, provider_id integer, user_id integer,
		name text, provider_vm_id text, password text, status text, desired_state text, instance_type text,
		updated_at datetime, deleted_at datetime)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO instances (id,provider_id,user_id,name,provider_vm_id,password,status,instance_type)
		VALUES (42,3,0,'demo','800','OldTest!7','running','vm')`).Error; err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	svc := new(TaskService)
	req := BillingPasswordTask{
		ResetPasswordTaskRequest: adminModel.ResetPasswordTaskRequest{InstanceId: 42, ProviderId: 3}, ProvisionID: "order-1",
	}
	const password = "NewTest!7"
	type admission struct {
		job     adminModel.Task
		created bool
		err     error
	}
	var wg sync.WaitGroup
	calls := make(chan admission, 5)
	for range cap(calls) {
		wg.Go(func() {
			job, created, err := svc.QueueBillingPassword(ctx, db, req, password)
			calls <- admission{job, created, err}
		})
	}
	wg.Wait()
	close(calls)
	var saved adminModel.Task
	created := 0
	for r := range calls {
		if r.err != nil || r.job.ID == 0 || saved.ID != 0 && saved.ID != r.job.ID {
			t.Fatalf("unexpected admission: %v", r.err)
		}
		saved = r.job
		if r.created {
			created++
		}
	}
	if created != 1 || strings.Contains(saved.TaskData, password) {
		t.Fatal("must create one task and not store plaintext")
	}
	if _, _, err := svc.QueueBillingPassword(ctx, db, req, "OtherTest!7"); !errors.Is(err, ErrBillingPasswordBusy) {
		t.Fatalf("parallel different password = %v", err)
	}
	var vm providerModel.Instance
	if err := db.First(&vm, 42).Error; err != nil {
		t.Fatal(err)
	}
	var input BillingPasswordTask
	if err := json.Unmarshal([]byte(saved.TaskData), &input); err != nil {
		t.Fatal(err)
	}
	other := input
	other.ProvisionID = "different-order"
	if _, err := other.open(); err == nil {
		t.Fatal("ciphertext decrypted outside its order")
	}
	failed := func(context.Context, uint, string, string, ...string) error { return errors.New(password) }
	if e := executeBillingPassword(ctx, db, &saved, vm, input, failed); e == nil || strings.Contains(e.Error(), password) {
		t.Fatal("must report a redacted failure")
	}
	if err := db.First(&vm, 42).Error; err != nil || vm.Password != "OldTest!7" {
		t.Fatal("password saved before provider confirmed")
	}
	set := func(_ context.Context, provider uint, id string, got string, old ...string) error {
		if provider != 3 || id != "800" || got != password || len(old) != 1 || old[0] != "OldTest!7" {
			t.Error("wrong password/target sent to existing provider")
		}
		return nil
	}
	if err := executeBillingPassword(ctx, db, &saved, vm, input, set); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&vm, 42).Error; err != nil || vm.Password != password || vm.ID != 42 || vm.Status != "running" {
		t.Fatal("did not save confirmed credential for same running instance")
	}
	if err := db.First(&saved, saved.ID).Error; err != nil || strings.Contains(saved.TaskData, "sealedCredential") ||
		strings.Contains(saved.TaskData, password) {
		t.Fatal("completed execution retained credential in the task")
	}
	if err := db.Model(&saved).Update("status", "completed").Error; err != nil {
		t.Fatal(err)
	}
	if job, created, err := svc.QueueBillingPassword(ctx, db, req, password); err != nil || created || job.ID != 0 || job.Status != "completed" {
		t.Fatalf("confirmed same-password replay = %d %q %v %v", job.ID, job.Status, created, err)
	}
	if err := db.Model(&vm).Update("status", "stopped").Error; err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.QueueBillingPassword(ctx, db, req, "OtherTest!7"); !errors.Is(err, ErrBillingPasswordBusy) {
		t.Fatalf("stopped instance = %v", err)
	}
	for _, invalid := range []string{"short", "Line\nBreak7!", "with:colon", "with space"} {
		if ValidBillingPassword(invalid) {
			t.Error("accepted unsupported password input")
		}
	}
}
