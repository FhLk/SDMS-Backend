package model

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// AuditLog is append-only through the API. Resource identifiers deliberately
// have no foreign keys so deleting a topic cannot delete its history.
type AuditLog struct {
	UUID       uuid.UUID      `gorm:"type:uuid;primaryKey;index:idx_audit_actor_cursor,priority:2;index:idx_audit_action_cursor,priority:2;index:idx_audit_target_cursor,priority:2" json:"uuid"`
	ActorUUID  *uuid.UUID     `gorm:"type:uuid;index:idx_audit_actor_cursor,priority:1" json:"actor_uuid"`
	ActorName  string         `gorm:"size:300;not null" json:"actor_name"`
	Action     string         `gorm:"size:64;not null;index:idx_audit_action_cursor,priority:1" json:"action"`
	Resource   string         `gorm:"size:32;not null" json:"resource"`
	TargetUUID *uuid.UUID     `gorm:"type:uuid;index:idx_audit_target_cursor,priority:1" json:"target_uuid"`
	Metadata   datatypes.JSON `gorm:"type:jsonb;not null;default:'{}'" json:"metadata"`
	CreatedAt  time.Time      `gorm:"not null" json:"created_at"`
}

func (log *AuditLog) BeforeCreate(tx *gorm.DB) error {
	key := UUIDModel{UUID: log.UUID}
	if err := key.BeforeCreate(tx); err != nil {
		return err
	}
	log.UUID = key.UUID
	return nil
}
