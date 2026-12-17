package provision

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	adminModel "oneclickvirt/model/admin"
	"oneclickvirt/service/task"
)

func TestResetPasswordRequiresOrderOwnerAndNode(t *testing.T) {
	t.Setenv("JWT_SIGNING_KEY", "synthetic-test-only-key")
	ctx := context.Background()
	s, in, actor, notified := fixture(t)
	req, _, err := s.Submit(ctx, actor, in, "")
	if err != nil {
		t.Fatal(err)
	}
	s.queuePassword = new(task.TaskService).QueueBillingPassword
	for _, statement := range []string{
		"ALTER TABLE instances ADD COLUMN instance_type text",
		"ALTER TABLE instances ADD COLUMN user_id integer DEFAULT 0",
		"INSERT INTO instances (id, provider_id, name, password, status) VALUES (42, 1, 'guest', 'OldTest!7', 'running')",
	} {
		if err := s.db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := s.db.AutoMigrate(&adminModel.SystemConfig{}); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Model(&adminModel.Task{}).Where("id = ?", req.TaskID).
		Updates(map[string]any{"status": "completed", "instance_id": 42}).Error; err != nil {
		t.Fatal(err)
	}
	bound := actor
	bound.BoundProviderID = in.ProviderID
	otherNode, otherOperator := bound, bound
	otherNode.BoundProviderID++
	otherOperator.OperatorID++
	for _, a := range []Actor{actor, otherNode, otherOperator} {
		if _, err := s.ResetPassword(ctx, a, req.ProvisionID, "NewTest!7"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("out-of-scope reset accepted: %v", err)
		}
	}
	got, err := s.ResetPassword(ctx, bound, req.ProvisionID, "NewTest!7")
	if err != nil || got.Status != "queued" || got.TaskID == 0 || notified.Load() != 2 {
		t.Fatalf("reset result = %#v; %v; notifications %d", got, err, notified.Load())
	}
	status, err := s.GetPasswordReset(ctx, bound, req.ProvisionID, got.TaskID)
	if err != nil || status != got {
		t.Fatalf("lookup result = %#v, %v", status, err)
	}
	raw, _ := json.Marshal(status)
	if strings.Contains(string(raw), "password") || strings.Contains(string(raw), "sealed") {
		t.Fatal("status exposed credentials")
	}
	for _, a := range []Actor{actor, otherNode, otherOperator} {
		if _, err := s.GetPasswordReset(ctx, a, req.ProvisionID, got.TaskID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("out-of-scope status accepted: %v", err)
		}
	}
	vm, providerID := uint(42), in.ProviderID
	for _, data := range []string{`{"instanceId":42,"newPassword":"oldAdminTest"}`,
		`{"instanceId":42,"billingProvisionId":"different-order"}`} {
		job := adminModel.Task{InstanceID: &vm, ProviderID: &providerID, TaskType: "reset-password", Status: "completed", TaskData: data}
		if err := s.db.Create(&job).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := s.GetPasswordReset(ctx, bound, req.ProvisionID, job.ID); !errors.Is(err, ErrNotFound) {
			t.Fatal("read a task that did not match the billing order")
		}
	}
}
