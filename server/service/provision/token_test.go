package provision

import (
	"context"
	"encoding/json"
	"errors"
	adminModel "oneclickvirt/model/admin"
	authModel "oneclickvirt/model/auth"
	providerModel "oneclickvirt/model/provider"
	"regexp"
	"strings"
	"testing"
)

func TestProvisionTokenIsBoundToNodeAndStoresOnlyHash(t *testing.T) {
	s, input, actor, _ := fixture(t)
	ctx := context.Background()
	if err := s.db.AutoMigrate(&authModel.ApiToken{}); err != nil {
		t.Fatal(err)
	}
	second := providerModel.Provider{Name: "other", Type: "docker", OwnerAdminID: actor.OperatorID}
	otherOwner := providerModel.Provider{Name: "not mine", Type: "docker", OwnerAdminID: 99}
	for _, p := range []*providerModel.Provider{&second, &otherOwner} {
		if err := s.db.Create(p).Error; err != nil {
			t.Fatal(err)
		}
	}
	info, raw, err := s.CreateToken(ctx, actor, "operator", "normal_admin", TokenInput{"mofang", input.ProviderID, 30})
	if err != nil || !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(raw) {
		t.Fatalf("issuance failed: %v", err)
	}
	if _, _, err := s.CreateToken(ctx, actor, "operator", "normal_admin", TokenInput{"bad", otherOwner.ID, 30}); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, _, err := s.CreateToken(ctx, actor, "operator", "normal_admin", TokenInput{"bad", input.ProviderID, 0}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	var row authModel.ApiToken
	if err := s.db.Take(&row, info.ID).Error; err != nil || row.Token == raw || row.Token != digest(raw) || row.ProviderID != input.ProviderID {
		t.Fatal("incorrect stored credential")
	}
	list, err := s.ListTokens(ctx, actor)
	data, _ := json.Marshal(list)
	if err != nil || len(list) != 1 || strings.Contains(string(data), raw) || strings.Contains(string(data), row.Token) {
		t.Fatal("credential leaked into token listing")
	}
	bound := actor
	bound.BoundProviderID = input.ProviderID
	if err := s.CheckTokenNode(ctx, bound); err != nil {
		t.Fatal(err)
	}
	own, created, err := s.Submit(ctx, bound, input, "")
	if err != nil || !created {
		t.Fatalf("bound node submit: %v", err)
	}
	replay, created, err := s.Submit(ctx, bound, input, "")
	if err != nil || created || own.ProvisionID != replay.ProvisionID {
		t.Fatalf("rotated token changed order identity: %v", err)
	}
	viaLogin, err := s.scopeOrder(ctx, actor, own.ProvisionID)
	if err != nil || viaLogin != bound {
		t.Fatalf("account session was not bound to its order node: %#v, %v", viaLogin, err)
	}
	if _, err := s.scopeOrder(ctx, Actor{OperatorID: 99}, own.ProvisionID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another operator scoped to the order: %v", err)
	}
	if _, err := s.scopeOrder(ctx, Actor{OperatorID: actor.OperatorID, ProviderOwnerID: 99}, own.ProvisionID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("account without node permission scoped to order: %v", err)
	}
	different := input
	different.ProviderID = second.ID
	different.ExternalRef = "mofang:3:842"
	other, _, err := s.Submit(ctx, actor, different, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Submit(ctx, bound, different, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-node submit: %v", err)
	}
	if _, err := s.Get(ctx, bound, other.ProvisionID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-node UUID: %v", err)
	}
	if _, err := s.ByExternalRef(ctx, bound, different.ExternalRef); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-node business reference: %v", err)
	}
	if _, err := s.GuestPassword(ctx, bound, other.ProvisionID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-node credentials: %v", err)
	}
	if err := s.db.Exec("INSERT INTO instances (id, provider_id, name, status, password) VALUES (42, ?, 'test-guest', 'running', 'synthetic-guest-fixture')", input.ProviderID).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Model(&adminModel.Task{}).Where("id = ?", own.TaskID).Updates(map[string]any{"instance_id": 42, "status": "completed"}).Error; err != nil {
		t.Fatal(err)
	}
	ready, err := s.Get(ctx, bound, own.ProvisionID)
	wire, _ := json.Marshal(ready)
	if err != nil || strings.Contains(string(wire), "synthetic-guest-fixture") {
		t.Fatal("order status leaked credentials")
	}
	if _, err := s.GuestPassword(ctx, actor, own.ProvisionID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("guest access must require service token: %v", err)
	}
	if got, err := s.GuestPassword(ctx, bound, own.ProvisionID); err != nil || got.Password != "synthetic-guest-fixture" {
		t.Fatalf("matched guest credential was unavailable: %v", err)
	}

	if got, err := s.GuestPassword(ctx, viaLogin, own.ProvisionID); err != nil || got.Password != "synthetic-guest-fixture" {
		t.Fatal("login session could not access credentials for its own order")
	}
	if err := s.db.Model(&providerModel.Provider{}).Where("id = ?", input.ProviderID).Update("owner_admin_id", 99).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, bound, own.ProvisionID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("transferred node still accessible: %v", err)
	}
	if err := s.RevokeToken(ctx, Actor{OperatorID: 99}, info.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong operator revoked credential: %v", err)
	}
	if err := s.RevokeToken(ctx, actor, info.ID); err != nil {
		t.Fatal(err)
	}
}
