package task

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	adminModel "oneclickvirt/model/admin"
	providerModel "oneclickvirt/model/provider"
)

func TestExpiryDeletionQueuesGuardedDeleteWithoutRemovingGuestRecord(t *testing.T) {
	db := setupCancellationTestDB(t)
	if err := db.AutoMigrate(&providerModel.Provider{}); err != nil {
		t.Fatal(err)
	}
	dropSQLiteIndexes(t, db)
	if err := db.AutoMigrate(&providerModel.Instance{}); err != nil {
		t.Fatal(err)
	}
	node := providerModel.Provider{ID: 2, Name: "expiry", InstanceExpiryAction: providerModel.InstanceExpiryActionDelete}
	if err := db.Create(&node).Error; err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour)
	future := time.Now().Add(time.Hour)
	instances := []providerModel.Instance{
		{ID: 1, UUID: "expired", Name: "expired", ProviderID: node.ID, Status: "running", ExpiresAt: &past},
		{ID: 2, UUID: "renewed", Name: "renewed", ProviderID: node.ID, Status: "running", ExpiresAt: &future},
		{ID: 3, UUID: "busy", Name: "busy", ProviderID: node.ID, Status: "resetting", ExpiresAt: &past},
	}
	if err := db.Create(&instances).Error; err != nil {
		t.Fatal(err)
	}
	svc := newCancellationTaskService()
	ctx := context.Background()
	for _, tc := range []struct {
		instanceID, providerID uint
		want                   bool
	}{{2, 2, false}, {3, 2, false}, {1, 99, false}, {1, 2, true}, {1, 2, false}} {
		got, err := svc.QueueExpiredInstanceDeletion(ctx, db, tc.instanceID, tc.providerID)
		if err != nil || got != tc.want {
			t.Fatalf("instance %d queued=%t, want %t: %v", tc.instanceID, got, tc.want, err)
		}
	}
	var tasks []adminModel.Task
	if err := db.Find(&tasks).Error; err != nil || len(tasks) != 1 {
		t.Fatalf("expected one queued delete: %+v (%v)", tasks, err)
	}
	job := tasks[0]
	var data adminModel.DeleteInstanceTaskRequest
	if err := json.Unmarshal([]byte(job.TaskData), &data); err != nil || !data.AdminOperation || !data.ExpiryDeletion ||
		data.InstanceId != 1 || job.TaskType != "delete" || job.Status != "pending" {
		t.Fatalf("unexpected job: %+v %+v (%v)", job, data, err)
	}
	var saved providerModel.Instance
	if err := db.First(&saved, 1).Error; err != nil || saved.Status != "deleting" || saved.DeletedAt.Valid {
		t.Fatalf("instance must remain until worker confirms deletion: %+v (%v)", saved, err)
	}
	if err := db.Model(&node).Update("instance_expiry_action", providerModel.InstanceExpiryActionStop).Error; err != nil {
		t.Fatal(err)
	}
	if stillEligible, err := expiryDeletionEligible(db, saved, node.ID, time.Now()); err != nil || stillEligible {
		t.Fatalf("changed node policy must veto execution: %t (%v)", stillEligible, err)
	}
}
