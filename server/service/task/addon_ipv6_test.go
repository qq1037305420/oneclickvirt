package task

import (
	"context"
	"errors"
	"sync"
	"testing"

	adminModel "oneclickvirt/model/admin"
	providerModel "oneclickvirt/model/provider"
	"oneclickvirt/service/ipv6pool"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestIndependentIPv6QueueAndReconcile(t *testing.T) {
	t.Run("IPv4-only", func(t *testing.T) { testIndependentIPv6QueueAndReconcile(t, "nat_ipv4", "", "") })
	t.Run("legacy-dual-stack", func(t *testing.T) {
		testIndependentIPv6QueueAndReconcile(t, "nat_ipv4_ipv6", "2a01:4f8:12::2", "fd00::42")
	})
}

func testIndependentIPv6QueueAndReconcile(t *testing.T, network, originalPublic, originalPrivate string) {
	db, err := gorm.Open(sqlite.Open("file:independent-ipv6?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.AutoMigrate(&adminModel.Task{}, &adminModel.SystemConfig{}, &providerModel.ProviderIPv6Pool{}, &providerModel.Provider{}); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`INSERT INTO providers (id,uuid,name,type,owner_admin_id,enable_traffic_control,traffic_limited) VALUES (3,'provider-3','node-3','incus',17,true,false)`,
		`CREATE TABLE instances (id integer primary key, uuid text, provider text, provider_id integer, user_id integer, name text, provider_vm_id text, status text, network_type text, instance_type text, desired_state text, public_ip text, private_ip text, ssh_port integer, public_ipv6 text, ipv6_address text, max_traffic integer default 0, traffic_limited bool default false, egress_profile_id text, updated_at datetime, deleted_at datetime)`,
		`INSERT INTO instances (id,uuid,provider,provider_id,user_id,name,status,network_type,instance_type,public_ip,private_ip,ssh_port,max_traffic) VALUES (42,'instance-42','node-3',3,7,'guest','running','nat_ipv4','container','198.51.100.2','192.168.2.2',22000,102400)`,
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Exec("UPDATE instances SET network_type = ?, public_ipv6 = ?, ipv6_address = ? WHERE id = 42",
		network, originalPublic, originalPrivate).Error; err != nil {
		t.Fatal(err)
	}
	node, vm := uint(3), uint(42)
	tunnel := uint(8)
	const address = "2a01:4f8:12::10"
	for _, row := range []providerModel.ProviderIPv6Pool{
		{ProviderID: node, Address: "2a01:4f8:12::8", Source: ipv6pool.SourceTunnel, TunnelID: &tunnel},
		{ProviderID: node, Address: address, Source: "manual"},
		{ProviderID: node, Address: "2a01:4f8:12::11", Source: "manual"},
	} {
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	in := IndependentIPv6Request{ProviderID: node, InstanceID: vm, Domain: "guest", OwnerID: 17}
	wrong := in
	wrong.Domain = "different"
	if _, _, err := QueueIndependentIPv6(ctx, db, wrong); !errors.Is(err, ErrIPv6Target) {
		t.Fatalf("domain mismatch: %v", err)
	}
	wrong = in
	wrong.OwnerID = 18
	if _, _, err := QueueIndependentIPv6(ctx, db, wrong); !errors.Is(err, ErrIPv6Target) {
		t.Fatalf("owner mismatch: %v", err)
	}
	type result struct {
		job     adminModel.Task
		created bool
		err     error
	}
	var wg sync.WaitGroup
	results := make(chan result, 4)
	for range cap(results) {
		wg.Go(func() {
			job, created, err := QueueIndependentIPv6(ctx, db, in)
			results <- result{job, created, err}
		})
	}
	wg.Wait()
	close(results)
	var queued adminModel.Task
	count := 0
	for r := range results {
		if r.err != nil || r.job.ID == 0 || (queued.ID != 0 && queued.ID != r.job.ID) {
			t.Fatalf("queue result %+v", r)
		}
		queued = r.job
		if r.created {
			count++
		}
	}
	if count != 1 || queued.IsForceStoppable {
		t.Fatalf("queued %d jobs", count)
	}
	// Recheck actual enforcement after queuing. A configured quota is allowed,
	// but an actively restricted instance must not reach provider mutation.
	if err := db.Exec("UPDATE instances SET traffic_limited = true WHERE id = ?", vm).Error; err != nil {
		t.Fatal(err)
	}
	if err := executeIndependentIPv6(ctx, db, &queued, func(context.Context, uint, string, string) error {
		t.Fatal("traffic-restricted guest reached provider mutation")
		return nil
	}); !errors.Is(err, ErrIPv6Unavailable) {
		t.Fatalf("traffic guard: %v", err)
	}
	if err := db.Exec("UPDATE instances SET traffic_limited = false WHERE id = ?", vm).Error; err != nil {
		t.Fatal(err)
	}
	postFailure := errors.New("attachment uncertain")
	if err := executeIndependentIPv6(ctx, db, &queued, func(context.Context, uint, string, string) error { return postFailure }); !errors.Is(err, postFailure) {
		t.Fatalf("uncertain attachment: %v", err)
	}
	var binding providerModel.ProviderIPv6Pool
	if err := db.Where("instance_id = ?", vm).Take(&binding).Error; err != nil || binding.Address != address || binding.TunnelID != nil || binding.IndependentState != ipv6pool.IndependentIPv6Reserved {
		t.Fatalf("reservation not retained or used tunnel: %+v, %v", binding, err)
	}
	var guest providerModel.Instance
	if err := db.First(&guest, vm).Error; err != nil || guest.PublicIPv6 != originalPublic || guest.IPv6Address != originalPrivate {
		t.Fatalf("published uncertain address: %+v, %v", guest, err)
	}
	verify := func(_ context.Context, n uint, name, addr string) error {
		if n != node || name != "guest" || addr != address {
			t.Fatalf("reconciled wrong target: %d %q %q", n, name, addr)
		}
		return nil
	}
	if err := executeIndependentIPv6(ctx, db, &queued, verify); err != nil {
		t.Fatal(err)
	}
	wantPublic, wantPrivate := originalPublic, originalPrivate
	if network == "nat_ipv4" {
		wantPublic, wantPrivate = address, address
	}
	if err := db.First(&guest, vm).Error; err != nil || guest.PublicIPv6 != wantPublic || guest.IPv6Address != wantPrivate ||
		guest.Status != "running" || guest.NetworkType != network || guest.PublicIP != "198.51.100.2" ||
		guest.PrivateIP != "192.168.2.2" || guest.SSHPort != 22000 || guest.MaxTraffic != 102400 {
		t.Fatalf("wrong guest state after attachment: %+v, %v", guest, err)
	}
	if bound, err := ipv6pool.IPv6Binding(db, node, vm); err != nil || bound.Address != address || bound.IndependentState != ipv6pool.IndependentIPv6Ready {
		t.Fatalf("ready address not stored durably: %+v %v", bound, err)
	}
	if err := db.Delete(&queued).Error; err != nil {
		t.Fatal(err)
	}
	if _, created, err := QueueIndependentIPv6(ctx, db, in); err != nil || created {
		t.Fatalf("retry queued a new attachment after task deletion: %v %v", created, err)
	}
	if err := ipv6pool.NewServiceWithDB(db).ReleaseIPv6(vm); err != nil {
		t.Fatal(err)
	}
	if err := db.Where("provider_id = ? AND address = ?", node, address).Take(&binding).Error; err != nil ||
		binding.IsAllocated || binding.InstanceID != nil || binding.IndependentState != "" {
		t.Fatalf("release did not clear addon state: %+v %v", binding, err)
	}
}
