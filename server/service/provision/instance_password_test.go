package provision

import (
	"context"
	"errors"
	"strings"
	"testing"

	"oneclickvirt/model/admin"
	"oneclickvirt/service/task"
)

func TestDirectInstancePasswordWithoutProvision(t *testing.T) {
	t.Setenv("JWT_SIGNING_KEY", "synthetic-test-only-key")
	s, in, actor, notified := fixture(t)
	s.queuePassword = new(task.TaskService).QueueBillingPassword
	ctx := context.Background()
	for _, statement := range []string{
		"ALTER TABLE instances ADD COLUMN instance_type text",
		"ALTER TABLE instances ADD COLUMN user_id integer DEFAULT 0",
		"INSERT INTO instances (id,provider_id,name,password,status) VALUES (42,1,'legacy','OldTest!7','running'), (43,1,'another','OtherTest!7','running')",
	} {
		if err := s.db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := s.db.AutoMigrate(&admin.SystemConfig{}); err != nil {
		t.Fatal(err)
	}
	same, err := s.ResetInstancePassword(ctx, actor, in.ProviderID, 42, "legacy", "OldTest!7")
	if err != nil || same.Status != "succeeded" || same.TaskID != 0 || notified.Load() != 0 {
		t.Fatalf("no-op = %+v, %v", same, err)
	}
	first, err := s.ResetInstancePassword(ctx, actor, in.ProviderID, 42, "legacy", "NewTest!7")
	if err != nil || first.Status != "queued" || first.TaskID == 0 || notified.Load() != 1 {
		t.Fatalf("first = %+v, %v", first, err)
	}
	again, err := s.ResetInstancePassword(ctx, actor, in.ProviderID, 42, "legacy", "NewTest!7")
	if err != nil || again != first || notified.Load() != 1 {
		t.Fatalf("retry = %+v, %v", again, err)
	}
	if _, err := s.ResetInstancePassword(ctx, actor, in.ProviderID, 42, "legacy", "Different!7"); !errors.Is(err, ErrPasswordResetBusy) {
		t.Fatalf("different concurrent password: %v", err)
	}
	var job admin.Task
	if err := s.db.First(&job, first.TaskID).Error; err != nil || strings.Contains(job.TaskData, "NewTest!7") || !strings.Contains(job.TaskData, "sealedCredential") {
		t.Fatalf("credentials not safely sealed: %v", err)
	}
	if got, err := s.GetInstancePasswordReset(ctx, actor, in.ProviderID, 42, "legacy", first.TaskID); err != nil || got != first {
		t.Fatalf("lookup = %+v, %v", got, err)
	}
	other := actor
	other.OperatorID++
	if _, err := s.GetInstancePasswordReset(ctx, other, in.ProviderID, 42, "legacy", first.TaskID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other operator could observe task: %v", err)
	}
	if _, err := s.GetInstancePasswordReset(ctx, actor, in.ProviderID, 43, "another", first.TaskID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other instance could observe task: %v", err)
	}
	if got, err := s.InstanceGuestPassword(ctx, actor, in.ProviderID, 42, "legacy"); err != nil || got.Password != "OldTest!7" {
		t.Fatalf("guest credential unavailable: %v", err)
	}
}
