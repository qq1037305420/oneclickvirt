package task

import (
	"errors"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	adminModel "oneclickvirt/model/admin"
	provisionModel "oneclickvirt/model/provision"
)

func TestTransferBillingReinstallCorrelatesReplacement(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err = db.AutoMigrate(&adminModel.Task{}, &provisionModel.Request{}); err != nil {
		t.Fatal(err)
	}
	oldID, node := uint(10), uint(8)
	initial := adminModel.Task{TaskType: "create", Status: "completed", InstanceID: &oldID, ProviderID: &node}
	if err = db.Create(&initial).Error; err != nil {
		t.Fatal(err)
	}
	order := provisionModel.Request{ID: "order-id", ProviderID: node, TaskID: initial.ID}
	if err = db.Create(&order).Error; err != nil {
		t.Fatal(err)
	}
	data := `{"billingReinstallProvisionId":"order-id","billingCreationTaskId":1}`
	assertID := func(want uint) {
		t.Helper()
		var got adminModel.Task
		if err := db.First(&got, initial.ID).Error; err != nil || got.InstanceID == nil || *got.InstanceID != want {
			t.Fatalf("correlation is %v, want %d: %v", got.InstanceID, want, err)
		}
	}
	rollback := errors.New("rollback")
	if err = db.Transaction(func(tx *gorm.DB) error {
		if err := transferBillingReinstall(tx, data, node, oldID, 11); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	assertID(10)
	if err = transferBillingReinstall(db, data, 9, oldID, 11); err == nil {
		t.Fatal("cross-node transfer accepted")
	}
	assertID(10)
	if err = transferBillingReinstall(db, data, node, oldID, 11); err != nil {
		t.Fatal(err)
	}
	assertID(11)
	if err := db.Unscoped().Delete(&initial).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		return transferBillingReinstall(tx, data, node, 11, 12)
	}); err != nil {
		t.Fatal("validated replacement must not depend on original task:", err)
	}
	if err := db.Take(&order, "id = ?", order.ID).Error; err != nil || order.InstanceID == nil || *order.InstanceID != 12 || order.CompletedAt == nil {
		t.Fatalf("durable association did not follow replacement: %#v, %v", order, err)
	}
}
