package provision

import "time"

// Request is the billing-side identity for one admission to the existing
// create queue. It contains no credentials, raw request body or task logs.
type Request struct {
	ID              string     `gorm:"primaryKey;size:36"`
	OperatorID      uint       `gorm:"not null;uniqueIndex:uq_provision_operator_ref,priority:1;uniqueIndex:uq_provision_operator_key,priority:1"`
	ExternalRef     string     `gorm:"not null;size:128"`
	ExternalRefHash string     `gorm:"not null;size:64;uniqueIndex:uq_provision_operator_ref,priority:2"`
	IdempotencyHash string     `gorm:"not null;size:64;uniqueIndex:uq_provision_operator_key,priority:2"`
	PayloadHash     string     `gorm:"not null;size:64"`
	ProviderID      uint       `gorm:"not null"`
	DomainHash      *string    `gorm:"size:64;index"` // Exact submitted domain before the guest row exists.
	TaskID          uint       `gorm:"not null;index"`
	InstanceID      *uint      // Bound when the worker creates the instance record.
	CompletedAt     *time.Time // Successful provisioning, independent of task retention.
	CreatedAt       time.Time
}

func (Request) TableName() string { return "provision_requests" }
