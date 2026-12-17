package provision

import (
	"context"
	"errors"
	"testing"
	"time"

	provisionModel "oneclickvirt/model/provision"
)

func TestDomainLookupWithoutExternalRef(t *testing.T) {
	s, in, actor, _ := fixture(t)
	ctx := context.Background()
	in.ExternalRef = ""
	if _, _, err := s.Submit(ctx, actor, in, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing key accepted: %v", err)
	}
	first, created, err := s.Submit(ctx, actor, in, "stable-order-key")
	if err != nil || !created || first.ExternalRef != "" {
		t.Fatalf("first submission = %+v, %v, %v", first, created, err)
	}
	got, created, err := s.Submit(ctx, actor, in, "stable-order-key")
	if err != nil || created || got.ProvisionID != first.ProvisionID {
		t.Fatalf("repeat submission = %+v, %v, %v", got, created, err)
	}
	lookedUp, err := s.ByDomain(ctx, actor, in.ProviderID, in.Name)
	if err != nil || lookedUp.Domain != in.Name || lookedUp.ProvisionID != first.ProvisionID ||
		lookedUp.Status != "queued" || lookedUp.InstanceID != nil {
		t.Fatalf("lookup while queued = %+v, %v", lookedUp, err)
	}
	for _, args := range []struct {
		actor Actor
		name  string
	}{
		{Actor{OperatorID: 99}, in.Name},
		{Actor{OperatorID: actor.OperatorID, ProviderOwnerID: 99}, in.Name},
		{Actor{OperatorID: actor.OperatorID, BoundProviderID: in.ProviderID + 1}, in.Name},
		{actor, "DEV-841"},
	} {
		if _, err := s.ByDomain(ctx, args.actor, in.ProviderID, args.name); !errors.Is(err, ErrNotFound) {
			t.Fatalf("case- or scope-mismatched lookup: %+v, %v", args, err)
		}
	}
	if _, _, err := s.Submit(ctx, actor, in, "different-order-key"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ByDomain(ctx, actor, in.ProviderID, in.Name); !errors.Is(err, ErrConflict) {
		t.Fatalf("ambiguous pending lookup: %v", err)
	}
}

func TestDomainLookupUsesQueuedLegacyOrderOnUpgrade(t *testing.T) {
	s, in, actor, _ := fixture(t)
	ctx := context.Background()
	order, _, err := s.Submit(ctx, actor, in, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.db.Exec("UPDATE provision_requests SET domain_hash = NULL WHERE id = ?", order.ProvisionID).Error; err != nil {
		t.Fatal(err)
	}
	got, err := s.ByDomain(ctx, actor, in.ProviderID, in.Name)
	if err != nil || got.ProvisionID != order.ProvisionID || got.Status != "queued" || got.InstanceID != nil {
		t.Fatalf("legacy queued lookup = %+v, %v", got, err)
	}
}

func TestDomainLookupUsesLiveLegacyBinding(t *testing.T) {
	s, in, actor, _ := fixture(t)
	ctx := context.Background()
	order, _, err := s.Submit(ctx, actor, in, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.db.Exec("INSERT INTO instances (id, provider_id, name, status) VALUES (42, ?, ?, 'running')", in.ProviderID, in.Name).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Exec("UPDATE provision_requests SET instance_id = 42, domain_hash = NULL WHERE id = ?", order.ProvisionID).Error; err != nil {
		t.Fatal(err)
	}
	finish := s.db.Model(&provisionModel.Request{}).Where("id = ?", order.ProvisionID).Update("completed_at", time.Now())
	if finish.Error != nil {
		t.Fatal(finish.Error)
	}
	if err := s.db.Exec("DELETE FROM tasks WHERE id = ?", order.TaskID).Error; err != nil {
		t.Fatal(err)
	}
	got, err := s.ByDomain(ctx, actor, in.ProviderID, in.Name)
	if err != nil || got.ProvisionID != order.ProvisionID || got.Status != "succeeded" || got.Instance == nil || got.Instance.ID != 42 {
		t.Fatalf("legacy bound result = %+v, %v", got, err)
	}
	if err := s.db.Exec("INSERT INTO instances (id, provider_id, name, status) VALUES (43, ?, ?, 'running')", in.ProviderID, in.Name).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.ByDomain(ctx, actor, in.ProviderID, in.Name); !errors.Is(err, ErrConflict) {
		t.Fatalf("same node duplicate = %v", err)
	}
	if err := s.db.Exec("UPDATE instances SET deleted_at = ? WHERE id = 42", time.Now()).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.ByDomain(ctx, actor, in.ProviderID, in.Name); !errors.Is(err, ErrNotFound) {
		t.Fatalf("reused name must not return deleted order: %v", err)
	}
}
