package task

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"oneclickvirt/global"
	adminModel "oneclickvirt/model/admin"
	providerModel "oneclickvirt/model/provider"
	providerService "oneclickvirt/service/provider"
	"oneclickvirt/utils"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

var (
	billingPasswordPattern  = regexp.MustCompile(`^[A-Za-z0-9!@#%^*_.+=?~-]{8,64}$`)
	ErrBillingPasswordBusy  = errors.New("instance must be running with no other operation pending")
	ErrBillingPasswordQueue = errors.New("password reset could not be queued")
)

func ValidBillingPassword(password string) bool { return billingPasswordPattern.MatchString(password) }

type BillingPasswordTask struct {
	adminModel.ResetPasswordTaskRequest
	ProvisionID      string `json:"billingProvisionId,omitempty"`
	DirectOperatorID uint   `json:"directOperatorId,omitempty"`
	Sealed           string `json:"sealedCredential,omitempty"`
}

func (r BillingPasswordTask) binding() []byte {
	if r.DirectOperatorID != 0 {
		return fmt.Appendf(nil, "direct/%d/%d/%d", r.DirectOperatorID, r.ProviderId, r.InstanceId)
	}
	return fmt.Appendf(nil, "%s/%d/%d", r.ProvisionID, r.ProviderId, r.InstanceId)
}

func billingPasswordCipher() (cipher.AEAD, error) {
	secret := utils.GetJWTKey()
	if secret == "" {
		return nil, ErrBillingPasswordQueue
	}
	h := hmac.New(sha256.New, []byte(secret))
	_, _ = h.Write([]byte("oneclickvirt/billing-guest-password/v1"))
	b, err := aes.NewCipher(h.Sum(nil))
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(b)
}

func (r *BillingPasswordTask) seal(password string) error {
	aead, err := billingPasswordCipher()
	if err != nil {
		return err
	}
	// Random nonce is included by the AEAD implementation.
	r.Sealed = base64.RawURLEncoding.EncodeToString(aead.Seal(nil, nil, []byte(password), r.binding()))
	return nil
}

func (r BillingPasswordTask) open() (string, error) {
	aead, err := billingPasswordCipher()
	if err != nil {
		return "", err
	}
	raw, err := base64.RawURLEncoding.DecodeString(r.Sealed)
	if err != nil {
		return "", err
	}
	plain, err := aead.Open(nil, nil, raw, r.binding())
	if err != nil || !ValidBillingPassword(string(plain)) {
		return "", errors.New("invalid queued guest credential")
	}
	return string(plain), nil
}

func passwordEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// QueueBillingPassword serializes with the normal instance lifecycle. It
// reuses an in-flight task for the same password and never queues over another
// instance operation. A confirmed same-password retry has no side effects.
func (s *TaskService) QueueBillingPassword(ctx context.Context, db *gorm.DB, p BillingPasswordTask, password string) (job adminModel.Task, created bool, err error) {
	if err := p.seal(password); err != nil {
		return job, false, ErrBillingPasswordQueue
	}
	data, err := json.Marshal(p)
	if err != nil {
		return job, false, ErrBillingPasswordQueue
	}
	var isolation []*sql.TxOptions
	if db.Dialector.Name() == "mysql" {
		// A repeatable-read snapshot opened by the task gate can predate a
		// task created by the transaction that held the instance lock.
		isolation = append(isolation, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	}
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.EnsureTaskPoolAcceptingInTx(tx); err != nil {
			return ErrBillingPasswordQueue
		}
		var vm providerModel.Instance
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id", "provider_id", "user_id", "instance_type", "status", "password").
			Where("id = ? AND provider_id = ?", p.InstanceId, p.ProviderId).Take(&vm).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrBillingPasswordBusy
			}
			return ErrBillingPasswordQueue
		}
		var active adminModel.Task
		err := tx.Select("id", "instance_id", "provider_id", "task_type", "status", "task_data").
			Where("instance_id = ? AND status IN ?", vm.ID, []string{mainTaskStatusPending, mainTaskStatusProcessing, mainTaskStatusRunning, mainTaskStatusCancelling}).
			Order("id").Take(&active).Error
		if err == nil {
			var in BillingPasswordTask
			if active.TaskType == "reset-password" && json.Unmarshal([]byte(active.TaskData), &in) == nil &&
				in.ProvisionID == p.ProvisionID && in.DirectOperatorID == p.DirectOperatorID && in.ProviderId == p.ProviderId && in.InstanceId == p.InstanceId {
				current, err := in.open()
				if err == nil && passwordEqual(current, password) {
					job = active
					return nil
				}
			}
			return ErrBillingPasswordBusy
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrBillingPasswordQueue
		}
		if vm.Status != "running" {
			return ErrBillingPasswordBusy
		}
		if passwordEqual(vm.Password, password) {
			job.Status = mainTaskStatusCompleted
			return nil
		}
		job = adminModel.Task{
			UserID: vm.UserID, ProviderID: &vm.ProviderID, InstanceID: &vm.ID,
			TaskType: "reset-password", Status: mainTaskStatusPending, TaskData: string(data),
			TimeoutDuration: 600, EstimatedDuration: s.calculateEstimatedDuration("reset-password", vm.InstanceType),
		}
		// Same gate and reservation as the admin API, without calling the
		// global DB while a transaction is already holding a connection.
		if err := reserveInstanceOperationInTx(tx, &job); err != nil {
			return ErrBillingPasswordBusy
		}
		if err := tx.Create(&job).Error; err != nil {
			return ErrBillingPasswordQueue
		}
		created = true
		return nil
	}, isolation...)
	return job, created && err == nil, err
}

type guestPasswordSetter func(context.Context, uint, string, string, ...string) error

func executeBillingPassword(ctx context.Context, db *gorm.DB, job *adminModel.Task, vm providerModel.Instance, req BillingPasswordTask, set guestPasswordSetter) error {
	if job.ProviderID == nil || job.InstanceID == nil || *job.ProviderID != vm.ProviderID ||
		*job.InstanceID != vm.ID || req.ProviderId != vm.ProviderID || req.InstanceId != vm.ID {
		return errors.New("password reset target no longer matches")
	}
	password, err := req.open()
	if err != nil {
		return errors.New("queued guest password is no longer available")
	}
	if err := set(ctx, vm.ProviderID, providerInstanceIdentifier(vm), password, vm.Password); err != nil {
		// Provider errors can include command output. Never copy them into
		// task results or return them to the billing application.
		return errors.New("provider did not confirm the guest password change")
	}
	// Provider confirmed the change. Persist even if the HTTP caller has gone
	// away. Disable SQL interpolation logging on this credential write.
	persist, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.WithContext(persist).Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)}).
		Transaction(func(tx *gorm.DB) error {
			result := tx.Model(&providerModel.Instance{}).Where("id = ? AND provider_id = ? AND status = ?", vm.ID, vm.ProviderID, "running").
				Update("password", password)
			if result.Error != nil || result.RowsAffected != 1 {
				return errors.New("could not persist the guest credential")
			}
			// Leave only the order binding for status queries. Do not put
			// plaintext in task_data, as the legacy admin reset does.
			req.Sealed = ""
			raw, err := json.Marshal(req)
			if err != nil {
				return err
			}
			return tx.Model(&adminModel.Task{}).Where("id = ?", job.ID).Update("task_data", string(raw)).Error
		}); err != nil {
		return errors.New("guest credential changed on the node but could not be saved; reconcile in the admin panel")
	}
	return nil
}

func (s *TaskService) runBillingPassword(ctx context.Context, job *adminModel.Task, vm providerModel.Instance, req BillingPasswordTask) error {
	s.updateTaskProgress(job.ID, 50, "step.settingPassword")
	return executeBillingPassword(ctx, global.APP_DB, job, vm, req, providerService.GetProviderService().SetInstancePassword)
}
