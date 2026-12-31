package model

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrRemoteTunnelNotFound = errors.New("remote tunnel lease is unavailable")
	ErrRemoteTunnelConflict = errors.New("remote tunnel operation conflicts with current state")
	ErrRemoteTunnelQuota    = errors.New("remote tunnel device limit reached")
	ErrRemoteTunnelExpired  = errors.New("remote tunnel lease has expired")
)

// RemoteTunnelDevice permanently owns its subdomain and stores the current lease.
// Revision is a transaction CAS counter; SecurityGeneration is signed in JWTs.
type RemoteTunnelDevice struct {
	Id                 int64  `gorm:"primaryKey"`
	ScopeHash          string `gorm:"type:char(64);not null;uniqueIndex:uq_agent_client_remote_tunnel_scope"`
	Environment        string `gorm:"type:varchar(32);not null;index:idx_agent_client_remote_tunnel_active,priority:1;index:idx_agent_client_remote_tunnel_user_active,priority:1"`
	IssuerHash         string `gorm:"type:char(64);not null"`
	UserId             int    `gorm:"not null;index:idx_agent_client_remote_tunnel_user_active,priority:2"`
	DeviceId           string `gorm:"type:varchar(128);not null"`
	Subdomain          string `gorm:"type:varchar(63);not null;uniqueIndex:uq_agent_client_remote_tunnel_domain"`
	TombstoneAt        int64  `gorm:"not null;index:idx_agent_client_remote_tunnel_active,priority:3;index:idx_agent_client_remote_tunnel_user_active,priority:4"`
	LeaseId            string `gorm:"type:varchar(64);not null;uniqueIndex:uq_agent_client_remote_tunnel_lease"`
	InstanceId         string `gorm:"type:varchar(128);not null"`
	RunId              string `gorm:"type:varchar(64);not null;uniqueIndex:uq_agent_client_remote_tunnel_run"`
	ExpiresAt          int64  `gorm:"not null;index:idx_agent_client_remote_tunnel_active,priority:4;index:idx_agent_client_remote_tunnel_user_active,priority:5"`
	RevokedAt          int64  `gorm:"not null;index:idx_agent_client_remote_tunnel_active,priority:2;index:idx_agent_client_remote_tunnel_user_active,priority:3"`
	SecurityGeneration int64  `gorm:"not null"`
	Revision           int64  `gorm:"not null"`
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

func (RemoteTunnelDevice) TableName() string { return "agent_client_remote_tunnel_devices" }

// RemoteTunnelOperation records non-secret idempotency results in the same
// transaction as the lease mutation. Credentials are never persisted here.
type RemoteTunnelOperation struct {
	Id            int64  `gorm:"primaryKey;index:idx_agent_client_remote_tunnel_operation_expiry,priority:2"`
	OperationHash string `gorm:"type:char(64);not null;uniqueIndex:uq_agent_client_remote_tunnel_operation"`
	RequestHash   string `gorm:"type:char(64);not null"`
	LeaseId       string `gorm:"type:varchar(64);not null"`
	ExpiresAt     int64  `gorm:"not null;index:idx_agent_client_remote_tunnel_operation_expiry,priority:1"`
	Action        string `gorm:"type:varchar(16);not null"`
	CreatedAt     time.Time
}

func (RemoteTunnelOperation) TableName() string { return "agent_client_remote_tunnel_operations" }

// RemoteTunnelQuotaAnchor serializes the small per-environment control plane
// across application replicas and all three supported database dialects.
type RemoteTunnelQuotaAnchor struct {
	Id        int64  `gorm:"primaryKey"`
	ScopeHash string `gorm:"type:char(64);not null;uniqueIndex:uq_agent_client_remote_tunnel_quota_scope"`
	Revision  int64  `gorm:"not null"`
}

func (RemoteTunnelQuotaAnchor) TableName() string { return "agent_client_remote_tunnel_quota_anchors" }

func MigrateRemoteTunnels(db *gorm.DB) error {
	return db.AutoMigrate(&RemoteTunnelDevice{}, &RemoteTunnelOperation{}, &RemoteTunnelQuotaAnchor{})
}

type RemoteTunnelMutation struct {
	Action             string
	Environment        string
	IssuerHash         string
	ScopeHash          string
	OperationHash      string
	RequestHash        string
	UserId             int
	DeviceId           string
	InstanceId         string
	LeaseId            string
	NewLeaseId         string
	NewRunId           string
	NewSubdomain       string
	SecurityGeneration int64
	Now                int64
	ExpiresAt          int64
	UserLimit          int64
	GlobalLimit        int64
	Admin              bool
}

// MutateRemoteTunnel preserves domain ownership, quota and idempotency in one
// transaction. The first write also takes SQLite's writer lock before reads.
func MutateRemoteTunnel(ctx context.Context, db *gorm.DB, input RemoteTunnelMutation) (RemoteTunnelDevice, error) {
	var result RemoteTunnelDevice
	var lastError error
	for range 4 {
		lastError = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			anchor := RemoteTunnelQuotaAnchor{ScopeHash: input.Environment}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&anchor).Error; err != nil {
				return err
			}
			var quota RemoteTunnelQuotaAnchor
			if err := lockForUpdate(tx).Where("scope_hash = ?", input.Environment).First(&quota).Error; err != nil {
				return err
			}
			if err := tx.Model(&RemoteTunnelQuotaAnchor{}).Where("id = ?", quota.Id).
				Update("revision", gorm.Expr("revision + ?", 1)).Error; err != nil {
				return err
			}

			// Idempotency is retained for 24 hours after the recorded result's
			// expiry. Prune a bounded batch under the environment writer lock.
			var expiredOperationIDs []int64
			if err := tx.Model(&RemoteTunnelOperation{}).
				Where("expires_at < ?", input.Now-24*60*60).
				Order("expires_at").Order("id").Limit(128).Pluck("id", &expiredOperationIDs).Error; err != nil {
				return err
			}
			if len(expiredOperationIDs) > 0 {
				if err := tx.Where("id IN ?", expiredOperationIDs).Delete(&RemoteTunnelOperation{}).Error; err != nil {
					return err
				}
			}
			if !input.Admin && input.Action != "revoke" {
				var user User
				if err := tx.Select("id", "status").First(&user, input.UserId).Error; err != nil {
					return err
				}
				if user.Status != common.UserStatusEnabled {
					return ErrRemoteTunnelNotFound
				}
			}

			var previous RemoteTunnelOperation
			priorError := tx.Where("operation_hash = ?", input.OperationHash).First(&previous).Error
			if priorError != nil && !errors.Is(priorError, gorm.ErrRecordNotFound) {
				return priorError
			}
			if priorError == nil {
				if previous.RequestHash != input.RequestHash || previous.Action != input.Action {
					return ErrRemoteTunnelConflict
				}
				if err := tx.Where("lease_id = ?", previous.LeaseId).First(&result).Error; err != nil {
					if errors.Is(err, gorm.ErrRecordNotFound) {
						return ErrRemoteTunnelNotFound
					}
					return err
				}
				if input.Action != "revoke" {
					if result.RevokedAt != 0 || result.ExpiresAt <= input.Now || previous.ExpiresAt <= input.Now ||
						previous.ExpiresAt > result.ExpiresAt {
						return ErrRemoteTunnelExpired
					}
					// A later renewal must not change an earlier operation's
					// response or cause that valid retry to become stale.
					result.ExpiresAt = previous.ExpiresAt
				}
				return nil
			}

			var device RemoteTunnelDevice
			query := tx.Where("scope_hash = ?", input.ScopeHash)
			if input.Admin {
				query = tx.Where("lease_id = ? AND environment = ?", input.LeaseId, input.Environment)
			}
			err := lockForUpdate(query).First(&device).Error
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			exists := err == nil
			if exists && !input.Admin && (device.UserId != input.UserId || device.DeviceId != input.DeviceId ||
				device.Environment != input.Environment || device.IssuerHash != input.IssuerHash) {
				return ErrRemoteTunnelNotFound
			}
			if input.Action != "create" && (!exists || device.LeaseId != input.LeaseId ||
				(!input.Admin && device.InstanceId != input.InstanceId)) {
				return ErrRemoteTunnelNotFound
			}

			if input.Action == "create" {
				if exists && device.TombstoneAt != 0 {
					return ErrRemoteTunnelNotFound
				}
				if exists && device.RevokedAt == 0 && device.ExpiresAt > input.Now {
					return ErrRemoteTunnelConflict
				}
				var total, userTotal int64
				active := tx.Model(&RemoteTunnelDevice{}).Where("environment = ? AND revoked_at = ? AND tombstone_at = ? AND expires_at > ?", input.Environment, 0, 0, input.Now)
				if err := active.Count(&total).Error; err != nil {
					return err
				}
				if err := active.Where("user_id = ?", input.UserId).Count(&userTotal).Error; err != nil {
					return err
				}
				if total >= input.GlobalLimit || userTotal >= input.UserLimit {
					return ErrRemoteTunnelQuota
				}
				if !exists {
					device = RemoteTunnelDevice{ScopeHash: input.ScopeHash, Environment: input.Environment, IssuerHash: input.IssuerHash,
						UserId: input.UserId, DeviceId: input.DeviceId, Subdomain: input.NewSubdomain,
						LeaseId: input.NewLeaseId, RunId: input.NewRunId, InstanceId: input.InstanceId,
						ExpiresAt: input.ExpiresAt, SecurityGeneration: input.SecurityGeneration, Revision: 1}
					if err := tx.Create(&device).Error; err != nil {
						return err
					}
				} else {
					values := map[string]any{"lease_id": input.NewLeaseId, "run_id": input.NewRunId, "instance_id": input.InstanceId,
						"expires_at": input.ExpiresAt, "revoked_at": 0, "security_generation": input.SecurityGeneration, "revision": device.Revision + 1}
					updated := tx.Model(&RemoteTunnelDevice{}).Where("id = ? AND revision = ?", device.Id, device.Revision).Updates(values)
					if updated.Error != nil {
						return updated.Error
					}
					if updated.RowsAffected != 1 {
						return ErrRemoteTunnelConflict
					}
					if err := tx.First(&device, device.Id).Error; err != nil {
						return err
					}
				}
			} else if input.Action == "renew" {
				if device.RevokedAt != 0 || device.ExpiresAt <= input.Now || device.SecurityGeneration != input.SecurityGeneration {
					return ErrRemoteTunnelExpired
				}
				updated := tx.Model(&RemoteTunnelDevice{}).Where("id = ? AND revision = ? AND revoked_at = ? AND expires_at > ?", device.Id, device.Revision, 0, input.Now).
					Updates(map[string]any{"expires_at": input.ExpiresAt, "revision": device.Revision + 1})
				if updated.Error != nil {
					return updated.Error
				}
				if updated.RowsAffected != 1 {
					return ErrRemoteTunnelConflict
				}
				device.ExpiresAt = input.ExpiresAt
				device.Revision++
			} else if input.Action == "revoke" {
				if device.RevokedAt == 0 {
					updated := tx.Model(&RemoteTunnelDevice{}).Where("id = ? AND revision = ?", device.Id, device.Revision).
						Updates(map[string]any{"revoked_at": input.Now, "revision": device.Revision + 1})
					if updated.Error != nil {
						return updated.Error
					}
					if updated.RowsAffected != 1 {
						return ErrRemoteTunnelConflict
					}
					device.RevokedAt = input.Now
					device.Revision++
				}
			} else {
				return ErrRemoteTunnelConflict
			}
			operation := RemoteTunnelOperation{OperationHash: input.OperationHash, RequestHash: input.RequestHash,
				Action: input.Action, LeaseId: device.LeaseId, ExpiresAt: device.ExpiresAt}
			if err := tx.Create(&operation).Error; err != nil {
				return err
			}
			result = device
			return nil
		})
		if lastError == nil {
			return result, nil
		}
		text := strings.ToLower(DatabaseErrorCause(lastError).Error())
		if !(strings.Contains(text, "database is locked") || strings.Contains(text, "sqlite_busy") ||
			strings.Contains(text, "deadlock") || strings.Contains(text, "serialization") ||
			strings.Contains(text, "could not serialize")) {
			break
		}
		if ctx.Err() != nil {
			return RemoteTunnelDevice{}, ctx.Err()
		}
	}
	return RemoteTunnelDevice{}, lastError
}

// GetRemoteTunnelLease bypasses caches; authorization must see current
// revocation and account status on the authoritative primary database.
func GetRemoteTunnelLease(ctx context.Context, db *gorm.DB, leaseID, runID string) (RemoteTunnelDevice, error) {
	var device RemoteTunnelDevice
	query := db.WithContext(ctx)
	if leaseID != "" {
		query = query.Where("lease_id = ?", leaseID)
	} else if runID != "" {
		query = query.Where("run_id = ?", runID)
	} else {
		return device, ErrRemoteTunnelNotFound
	}
	if err := query.First(&device).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return device, ErrRemoteTunnelNotFound
		}
		return device, err
	}
	var user User
	if err := db.WithContext(ctx).Select("id", "status").First(&user, device.UserId).Error; err != nil {
		return device, err
	}
	if user.Status != common.UserStatusEnabled {
		return device, ErrRemoteTunnelNotFound
	}
	return device, nil
}
