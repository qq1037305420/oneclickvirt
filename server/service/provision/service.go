package provision

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"oneclickvirt/global"
	adminModel "oneclickvirt/model/admin"
	providerModel "oneclickvirt/model/provider"
	provisionModel "oneclickvirt/model/provision"
	"oneclickvirt/service/admin/instance"
	"oneclickvirt/service/task"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrInvalid     = errors.New("invalid provision request")
	ErrConflict    = errors.New("idempotency key or externalRef already belongs to another request")
	ErrNotFound    = errors.New("provision or provider not found")
	ErrRejected    = errors.New("provider rejected the requested configuration")
	ErrQueue       = errors.New("provision queue did not accept the request")
	ErrUnavailable = errors.New("provision service unavailable")

	refPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
	namePattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	imagePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+-]{0,254}$`)
)

type Actor struct {
	OperatorID      uint
	ProviderOwnerID uint // nonzero for a node-scoped operator
	BoundProviderID uint // nonzero for a service token
}

type Input struct {
	ExternalRef    string `json:"externalRef"`
	Name           string `json:"name"`
	ProviderID     uint   `json:"provider_id"`
	Image          string `json:"image"`
	CPU            int    `json:"cpu"`
	Memory         int64  `json:"memory"` // MB
	Disk           int64  `json:"disk"`   // GB
	Bandwidth      int    `json:"bandwidth"`
	InstanceType   string `json:"instance_type"`
	NetworkType    string `json:"network_type"`
	TrafficLimitMB int64  `json:"trafficLimitMB,omitempty"` // MiB per provider cycle, zero is unlimited
	BillingManaged *bool  `json:"billingManaged,omitempty"`
}

type Failure struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Instance is a redacted result for syncing a billing host. It deliberately
// excludes passwords, keys, tokens, task command output and provider secrets.
type Instance struct {
	ID             uint       `json:"id"`
	Name           string     `json:"name"`
	Status         string     `json:"status"`
	ProviderID     uint       `json:"providerId"`
	PublicIP       string     `json:"publicIP"`
	PrivateIP      string     `json:"privateIP"`
	PublicIPv6     string     `json:"publicIPv6"`
	IPv6Address    string     `json:"ipv6Address"`
	NetworkType    string     `json:"networkType"`
	SSHHost        string     `json:"sshHost"`
	SSHPort        int        `json:"sshPort"`
	Username       string     `json:"username"`
	IsManualExpiry bool       `json:"isManualExpiry"`
	ExpiresAt      *time.Time `json:"expiresAt"`
}

type Result struct {
	ProvisionID string     `json:"provisionId"`
	ExternalRef string     `json:"externalRef,omitempty"`
	Domain      string     `json:"domain,omitempty"`
	TaskID      uint       `json:"taskId"`
	Status      string     `json:"status"`
	Progress    int        `json:"progress"`
	InstanceID  *uint      `json:"instanceId"`
	Instance    *Instance  `json:"instance,omitempty"`
	Error       *Failure   `json:"error,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
	CompletedAt *time.Time `json:"completedAt"`
}

type Service struct {
	db            *gorm.DB
	prepare       func(adminModel.CreateInstanceRequest, uint) (*instance.PreparedCreate, error)
	enqueue       func(*gorm.DB, uint, string, int) (*adminModel.Task, error)
	notify        func()
	queuePassword func(context.Context, *gorm.DB, task.BillingPasswordTask, string) (adminModel.Task, bool, error)
}

func NewService() *Service {
	queue := task.GetTaskService()
	return &Service{
		db:            global.APP_DB,
		prepare:       instance.NewService(queue).PrepareCreate,
		enqueue:       queue.EnqueueProvisionInTx,
		queuePassword: queue.QueueBillingPassword,
		notify: func() {
			if global.APP_SCHEDULER != nil {
				global.APP_SCHEDULER.TriggerTaskProcessing()
			}
		},
	}
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func normalize(in Input, key string) (Input, string, string, error) {
	in.ExternalRef, in.Name, in.Image = strings.TrimSpace(in.ExternalRef), strings.TrimSpace(in.Name), strings.TrimSpace(in.Image)
	in.InstanceType, in.NetworkType = strings.TrimSpace(in.InstanceType), strings.TrimSpace(in.NetworkType)
	key = strings.TrimSpace(key)
	if key == "" {
		key = in.ExternalRef
	}
	if (in.ExternalRef != "" && !refPattern.MatchString(in.ExternalRef)) || !refPattern.MatchString(key) {
		return Input{}, "", "", fmt.Errorf("%w: supply an Idempotency-Key when externalRef is absent; both accept 1–128 letters, digits, dots, underscores, colons or hyphens", ErrInvalid)
	}
	if !namePattern.MatchString(in.Name) || !imagePattern.MatchString(in.Image) || in.ProviderID == 0 ||
		in.CPU < 1 || in.CPU > 4096 || in.Memory < 1 || in.Memory > 16777216 ||
		in.Disk < 1 || in.Disk > 1048576 || in.Bandwidth < 0 || in.Bandwidth > 10000000 ||
		(in.InstanceType != "vm" && in.InstanceType != "container") ||
		(in.NetworkType != "" && !providerModel.IsInstanceNetworkType(in.NetworkType)) {
		return Input{}, "", "", fmt.Errorf("%w: check name, provider, image, size, instance type and network type", ErrInvalid)
	}
	if !validTrafficLimit(in.TrafficLimitMB) {
		return Input{}, "", "", fmt.Errorf("%w: trafficLimitMB out of range", ErrInvalid)
	}
	if in.BillingManaged == nil {
		enabled := true
		in.BillingManaged = &enabled
	}
	payload, err := json.Marshal(in)
	if err != nil {
		return Input{}, "", "", err
	}
	return in, digest(key), digest(string(payload)), nil
}

func (s *Service) available(actor Actor) error {
	if s.db == nil {
		return ErrUnavailable
	}
	if actor.OperatorID == 0 {
		return ErrNotFound
	}
	return nil
}

func verifyProvider(db *gorm.DB, actor Actor, id uint, lock bool) error {
	if actor.BoundProviderID != 0 && actor.BoundProviderID != id {
		return ErrNotFound
	}
	q := db.Model(&providerModel.Provider{}).Select("id").Where("id = ?", id)
	if actor.ProviderOwnerID != 0 {
		q = q.Where("owner_admin_id = ?", actor.ProviderOwnerID)
	}
	if lock {
		q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var row providerModel.Provider
	if err := q.Take(&row).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	} else {
		return err
	}
}

// match detects collisions on either billing identity. Case-sensitive
// identity comes from hashing rather than a database-dependent collation.
func match(db *gorm.DB, proposed provisionModel.Request, lock bool) (*provisionModel.Request, error) {
	var rows []provisionModel.Request
	query := db.Where("operator_id = ? AND (external_ref_hash = ? OR idempotency_hash = ?)",
		proposed.OperatorID, proposed.ExternalRefHash, proposed.IdempotencyHash)
	if lock {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	if err := query.Limit(2).Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	if len(rows) != 1 || rows[0].PayloadHash != proposed.PayloadHash ||
		rows[0].ExternalRefHash != proposed.ExternalRefHash ||
		rows[0].IdempotencyHash != proposed.IdempotencyHash {
		return nil, ErrConflict
	}
	return &rows[0], nil
}

func (s *Service) Submit(ctx context.Context, actor Actor, input Input, idempotencyKey string) (Result, bool, error) {
	if err := s.available(actor); err != nil {
		return Result{}, false, err
	}
	in, keyHash, payloadHash, err := normalize(input, idempotencyKey)
	if err != nil {
		return Result{}, false, err
	}
	if actor.BoundProviderID != 0 && actor.BoundProviderID != in.ProviderID {
		return Result{}, false, ErrNotFound
	}
	db := s.db.WithContext(ctx)
	storedRef := in.ExternalRef
	// Older schemas require a non-null, caller-unique ref. This disjoint
	// internal sentinel is never returned or accepted by ByExternalRef.
	if storedRef == "" {
		storedRef = "~" + keyHash
	}
	domainHash := digest(in.Name)
	proposed := provisionModel.Request{
		ID: uuid.NewString(), OperatorID: actor.OperatorID,
		ExternalRef: storedRef, ExternalRefHash: digest(storedRef),
		IdempotencyHash: keyHash, PayloadHash: payloadHash, ProviderID: in.ProviderID, DomainHash: &domainHash,
	}
	if found, err := match(db, proposed, false); err != nil {
		return Result{}, false, err
	} else if found != nil {
		result, err := s.render(db, actor, *found)
		return result, false, err
	}
	if err := verifyProvider(db, actor, in.ProviderID, false); err != nil {
		return Result{}, false, err
	}
	prepared, err := s.prepare(adminModel.CreateInstanceRequest{
		ProviderID: in.ProviderID, Name: in.Name, Image: in.Image, CPU: in.CPU,
		Memory: in.Memory, Disk: in.Disk, Bandwidth: in.Bandwidth,
		InstanceType: in.InstanceType, NetworkType: in.NetworkType,
	}, actor.ProviderOwnerID)
	if err != nil {
		// A concurrent first submission may have succeeded while this one
		// was doing admission checks. Prefer its stable record if present.
		if found, lookupErr := match(db, proposed, false); lookupErr != nil {
			return Result{}, false, lookupErr
		} else if found != nil {
			result, err := s.render(db, actor, *found)
			return result, false, err
		}
		return Result{}, false, fmt.Errorf("%w: %v", ErrRejected, err)
	}
	prepared.Task.ProvisionID = proposed.ID
	prepared.Task.ProvisionTrafficLimitMB = in.TrafficLimitMB
	if *in.BillingManaged {
		expiry := time.Now().UTC().AddDate(10, 0, 0)
		prepared.Task.ProvisionExpiresAt = &expiry
	}
	taskData, err := json.Marshal(prepared.Task)
	if err != nil {
		return Result{}, false, err
	}

	var row provisionModel.Request
	created := false
	err = db.Transaction(func(tx *gorm.DB) error {
		// Claim the correlation keys and reserve/enqueue in one transaction.
		// A failed enqueue rolls back the claim, so retries remain safe.
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&proposed).Error; err != nil {
			return err
		}
		found, err := match(tx, proposed, true)
		if err != nil {
			return err
		}
		if found == nil {
			return ErrUnavailable
		}
		row = *found
		if row.ID != proposed.ID { // Do not rely on driver-specific RowsAffected.
			return nil
		}
		if err := verifyProvider(tx, actor, in.ProviderID, true); err != nil {
			return err
		}
		if in.TrafficLimitMB > 0 {
			if _, err := requireMetering(tx, in.ProviderID); err != nil {
				return err
			}
		}
		work, err := s.enqueue(tx, in.ProviderID, string(taskData), prepared.Timeout)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrQueue, err)
		}
		if work == nil || work.ID == 0 {
			return ErrUnavailable
		}
		if err := tx.Model(&row).Update("task_id", work.ID).Error; err != nil {
			return err
		}
		created = true
		return nil
	})
	if err != nil {
		return Result{}, false, err
	}
	if created && s.notify != nil {
		s.notify()
	}
	result, err := s.render(db, actor, row)
	return result, created, err
}

func (s *Service) Get(ctx context.Context, actor Actor, id string) (Result, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return Result{}, ErrNotFound
	}
	return s.get(ctx, actor, "id = ?", parsed.String())
}

// ScopeOrder binds a signed-in operator to the node recorded for their order.
func ScopeOrder(ctx context.Context, actor Actor, id string) (Actor, error) {
	return (&Service{db: global.APP_DB}).scopeOrder(ctx, actor, id)
}

func (s *Service) scopeOrder(ctx context.Context, actor Actor, id string) (Actor, error) {
	if actor.BoundProviderID != 0 {
		return actor, nil
	}
	if err := s.available(actor); err != nil {
		return Actor{}, err
	}
	parsed, err := uuid.Parse(id)
	if err != nil {
		return Actor{}, ErrNotFound
	}
	db := s.db.WithContext(ctx)
	var row provisionModel.Request
	err = db.Select("provider_id").Where("id = ? AND operator_id = ?", parsed.String(), actor.OperatorID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Actor{}, ErrNotFound
	}
	if err != nil {
		return Actor{}, err
	}
	if row.ProviderID == 0 {
		return Actor{}, ErrNotFound
	}
	if err := verifyProvider(db, actor, row.ProviderID, false); err != nil {
		return Actor{}, err
	}
	actor.BoundProviderID = row.ProviderID
	return actor, nil
}

func (s *Service) ByExternalRef(ctx context.Context, actor Actor, ref string) (Result, error) {
	ref = strings.TrimSpace(ref)
	if !refPattern.MatchString(ref) {
		return Result{}, fmt.Errorf("%w: invalid externalRef", ErrInvalid)
	}
	return s.get(ctx, actor, "external_ref_hash = ?", digest(ref))
}

func (s *Service) get(ctx context.Context, actor Actor, filter string, value string) (Result, error) {
	if err := s.available(actor); err != nil {
		return Result{}, err
	}
	db := s.db.WithContext(ctx)
	var row provisionModel.Request
	q := db.Where("operator_id = ?", actor.OperatorID).Where(filter, value)
	if actor.BoundProviderID != 0 {
		q = q.Where("provider_id = ?", actor.BoundProviderID)
	}
	if err := q.Take(&row).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return Result{}, ErrNotFound
	} else if err != nil {
		return Result{}, err
	}
	return s.render(db, actor, row)
}

func (s *Service) render(db *gorm.DB, actor Actor, row provisionModel.Request) (Result, error) {
	if actor.ProviderOwnerID != 0 || actor.BoundProviderID != 0 {
		if err := verifyProvider(db, actor, row.ProviderID, false); err != nil {
			return Result{}, err
		}
	}
	out := Result{ProvisionID: row.ID, ExternalRef: row.ExternalRef, TaskID: row.TaskID, CreatedAt: row.CreatedAt, InstanceID: row.InstanceID, CompletedAt: row.CompletedAt}
	if strings.HasPrefix(out.ExternalRef, "~") {
		out.ExternalRef = ""
	}
	var work adminModel.Task
	err := db.Select("id", "status", "progress", "instance_id", "completed_at").
		Where("id = ? AND provider_id = ? AND task_type = ?", row.TaskID, row.ProviderID, "create").Take(&work).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		if row.CompletedAt != nil && row.InstanceID != nil && *row.InstanceID > 0 {
			out.Status, out.Progress = "succeeded", 100
			return renderInstance(db, row.ProviderID, out)
		}
		out.Status = "unknown"
		out.Error = &Failure{"TASK_UNAVAILABLE", "Provision task needs operator reconciliation; do not submit a replacement automatically."}
		return out, nil
	case err != nil:
		return Result{}, err
	}
	out.Progress, out.CompletedAt = work.Progress, work.CompletedAt
	if out.InstanceID == nil && work.InstanceID != nil && *work.InstanceID > 0 {
		// Older workers only wrote this link onto the task.
		out.InstanceID = work.InstanceID
	}
	switch work.Status {
	case "pending":
		out.Status = "queued"
	case "processing", "running", "cancelling":
		out.Status = "running"
	case "completed":
		if out.InstanceID == nil || *out.InstanceID == 0 {
			out.Status = "unknown"
			out.Error = &Failure{"RESULT_UNAVAILABLE", "Completed task is missing its instance ID; inspect it before retrying."}
			return out, nil
		}
		out.Status = "succeeded"
		return renderInstance(db, row.ProviderID, out)
	case "failed":
		out.Status, out.Error = "failed", &Failure{"PROVISION_FAILED", "Provisioning failed. Review the task in the admin panel before retrying."}
	case "cancelled":
		out.Status, out.Error = "cancelled", &Failure{"PROVISION_CANCELLED", "Provisioning was cancelled."}
	case "timeout":
		out.Status, out.Error = "failed", &Failure{"PROVISION_TIMEOUT", "Provisioning timed out. Reconcile the task before retrying."}
	default:
		out.Status, out.Error = "unknown", &Failure{"STATUS_UNAVAILABLE", "Provision task has an unrecognized status."}
	}
	return out, nil
}

func renderInstance(db *gorm.DB, providerID uint, out Result) (Result, error) {
	var vm providerModel.Instance
	err := db.Select("id", "name", "status", "provider_id", "public_ip", "private_ip", "public_ipv6", "ipv6_address", "network_type",
		"ssh_host", "ssh_port", "username", "is_manual_expiry", "expires_at").
		Where("id = ? AND provider_id = ?", *out.InstanceID, providerID).Take(&vm).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		// The original provisioning succeeded. A later deletion is
		// not a failed order and must not submit a replacement.
		return out, nil
	} else if err != nil {
		return Result{}, err
	}
	var node providerModel.Provider
	if err := db.Select("id", "endpoint", "port_ip", "network_type").Take(&node, providerID).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return Result{}, err
	}
	out.Instance = &Instance{
		ID: vm.ID, Name: vm.Name, Status: vm.Status, ProviderID: vm.ProviderID,
		PublicIP: providerModel.NATCustomerIPv4(vm, node), PrivateIP: vm.PrivateIP, PublicIPv6: vm.PublicIPv6,
		IPv6Address: vm.IPv6Address, NetworkType: vm.NetworkType, SSHHost: vm.SSHHost,
		SSHPort: vm.SSHPort, Username: vm.Username, IsManualExpiry: vm.IsManualExpiry, ExpiresAt: vm.ExpiresAt,
	}
	return out, nil
}
