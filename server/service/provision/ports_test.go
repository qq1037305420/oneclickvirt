package provision

import (
	"context"
	"errors"
	"oneclickvirt/model/admin"
	"oneclickvirt/model/provider"
	"testing"
)

func TestPortScopeAndAutomaticProtection(t *testing.T) {
	ctx := context.Background()
	s, in, actor, _ := fixture(t)
	req, _, err := s.Submit(ctx, actor, in, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.db.AutoMigrate(&provider.Port{}); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Exec("INSERT INTO instances (id,provider_id,name,status) VALUES (42,1,'client','running')").Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Model(&admin.Task{}).Where("id = ?", req.TaskID).Updates(map[string]any{"instance_id": 42, "status": "completed"}).Error; err != nil {
		t.Fatal(err)
	}
	p := provider.Port{InstanceID: 42, ProviderID: 1, GuestPort: 22, HostPort: 20000, PortType: "range_mapped", IsAutomatic: true}
	other := provider.Port{InstanceID: 43, ProviderID: 1, GuestPort: 80, HostPort: 20001, PortType: "manual"}
	if err := s.db.Create(&p).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetPorts(ctx, actor, req.ProvisionID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	actor.BoundProviderID = 1
	list, err := s.GetPorts(ctx, actor, req.ProvisionID)
	if err != nil || len(list) != 1 || list[0].ID != p.ID || !list[0].Automatic {
		t.Fatalf("%#v %v", list, err)
	}
	if _, err := s.DeletePort(ctx, actor, req.ProvisionID, p.ID); !errors.Is(err, ErrPortOperation) {
		t.Fatal("automatic port not protected", err)
	}
	if _, err := s.DeletePort(ctx, actor, req.ProvisionID, other.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("other instance port not protected", err)
	}
	if _, err := s.CreatePort(ctx, actor, req.ProvisionID, PortInput{GuestPort: 53, Protocol: "udp"}); !errors.Is(err, ErrInvalid) {
		t.Fatal("UDP accepted without product policy", err)
	}
}
