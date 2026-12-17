package task

import (
	"context"
	"errors"
	"testing"
	"time"

	adminModel "oneclickvirt/model/admin"
	providerModel "oneclickvirt/model/provider"
	provisionModel "oneclickvirt/model/provision"

	"gorm.io/gorm"
)

func TestDirectReinstallQueuesWithoutProvision(t *testing.T) {
	db := setupCancellationTestDB(t)
	if err := db.AutoMigrate(&providerModel.Provider{}); err != nil {
		t.Fatal(err)
	}
	dropSQLiteIndexes(t, db)
	if err := db.AutoMigrate(&providerModel.Instance{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&providerModel.Provider{ID: 8, Name: "node", OwnerAdminID: 7}).Error; err != nil {
		t.Fatal(err)
	}
	vm := providerModel.Instance{ID: 42, UUID: "instance", Name: "legacy-example", ProviderID: 8,
		Status: "running", InstanceType: "container"}
	if err := db.Create(&vm).Error; err != nil {
		t.Fatal(err)
	}
	svc, ctx := newCancellationTaskService(), context.Background()
	if _, err := svc.QueueDirectReinstall(ctx, db, 8, 42, 9, 9, vm.Name, "debian:12"); !errors.Is(err, ErrDirectReinstallTarget) {
		t.Fatalf("unauthorized node: %v", err)
	}
	if _, err := svc.QueueDirectReinstall(ctx, db, 8, 42, 7, 7, "other-name", "debian:12"); !errors.Is(err, ErrDirectReinstallTarget) {
		t.Fatalf("wrong name: %v", err)
	}
	job, err := svc.QueueDirectReinstall(ctx, db, 8, 42, 7, 7, vm.Name, "debian:12")
	if err != nil || job.ID == 0 || job.Status != "pending" {
		t.Fatalf("direct admission: %+v, %v", job, err)
	}
	again, err := svc.QueueDirectReinstall(ctx, db, 8, 42, 7, 7, vm.Name, "debian:12")
	if err != nil || again.ID != job.ID {
		t.Fatalf("matching retry: %+v, %v", again, err)
	}
	if _, err := svc.QueueDirectReinstall(ctx, db, 8, 42, 7, 7, vm.Name, "debian:13"); !errors.Is(err, ErrBillingReinstallBusy) {
		t.Fatalf("overlapping reinstall: %v", err)
	}
	var total int64
	if err := db.Model(&adminModel.Task{}).Where("task_type = ?", "reset").Count(&total).Error; err != nil || total != 1 {
		t.Fatalf("queued tasks: %d, %v", total, err)
	}
	if err := db.First(&vm, 42).Error; err != nil || vm.Status != "resetting" {
		t.Fatalf("operation reservation: %+v, %v", vm, err)
	}
}

func TestDirectReinstallTransfersOnlyPriorInstanceOnNode(t *testing.T) {
	db := setupCancellationTestDB(t)
	if err := db.AutoMigrate(&provisionModel.Request{}); err != nil {
		t.Fatal(err)
	}
	old, node, elsewhere := uint(10), uint(8), uint(9)
	now := time.Now()
	initial := adminModel.Task{TaskType: "create", Status: "completed", InstanceID: &old, ProviderID: &node}
	if err := db.Create(&initial).Error; err != nil {
		t.Fatal(err)
	}
	for _, order := range []provisionModel.Request{
		{ID: "durable", OperatorID: 1, InstanceID: &old, ProviderID: node, TaskID: 99, CompletedAt: &now},
		{ID: "legacy", OperatorID: 2, ProviderID: node, TaskID: initial.ID},
		{ID: "different-node", OperatorID: 3, InstanceID: &old, ProviderID: elsewhere, TaskID: 55, CompletedAt: &now},
	} {
		if err := db.Create(&order).Error; err != nil {
			t.Fatal(err)
		}
	}
	rollback := errors.New("rollback")
	data := `{"directReinstallActorId":1,"directReinstallInstanceId":10,"directReinstallDomain":"legacy-example"}`
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := transferBillingReinstall(tx, data, node, old, 11); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatalf("transaction rollback: %v", err)
	}
	var unchanged provisionModel.Request
	if err := db.First(&unchanged, "id = ?", "durable").Error; err != nil || unchanged.InstanceID == nil || *unchanged.InstanceID != old {
		t.Fatalf("unexpected write after rollback: %+v, %v", unchanged, err)
	}
	if err := db.Transaction(func(tx *gorm.DB) error { return transferBillingReinstall(tx, data, node, old, 11) }); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]uint{"durable": 11, "legacy": 11, "different-node": 10} {
		var order provisionModel.Request
		if err := db.First(&order, "id = ?", key).Error; err != nil || order.InstanceID == nil || *order.InstanceID != want || order.CompletedAt == nil {
			t.Fatalf("%s: %+v, %v", key, order, err)
		}
	}
	if err := db.First(&initial, initial.ID).Error; err != nil || initial.InstanceID == nil || *initial.InstanceID != 11 {
		t.Fatalf("historical task did not follow: %+v, %v", initial, err)
	}
}
