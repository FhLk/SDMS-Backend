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
	SchoolID  uuid.UUID      `gorm:"type:uuid;not null;index:idx_audit_school_cursor,priority:1" json:"-"`
	ID        uuid.UUID      `gorm:"type:uuid;primaryKey;index:idx_audit_school_cursor,priority:2;index:idx_audit_actor_cursor,priority:2;index:idx_audit_action_cursor,priority:2;index:idx_audit_target_cursor,priority:2;column:uuid" json:"audit_id"`
	ActorID   *uuid.UUID     `gorm:"type:uuid;index:idx_audit_actor_cursor,priority:1;column:actor_uuid" json:"actor_id"`
	ActorName string         `gorm:"size:300;not null" json:"actor_name"`
	Action    string         `gorm:"size:64;not null;index:idx_audit_action_cursor,priority:1" json:"action"`
	Resource  string         `gorm:"size:32;not null" json:"resource"`
	TargetID  *uuid.UUID     `gorm:"type:uuid;index:idx_audit_target_cursor,priority:1;column:target_uuid" json:"target_id"`
	Metadata  datatypes.JSON `gorm:"type:jsonb;not null;default:'{}'" json:"metadata"`
	CreatedAt time.Time      `gorm:"not null" json:"created_at"`
}

func (log *AuditLog) BeforeCreate(tx *gorm.DB) error {
	key := IDModel{ID: log.ID}
	if err := key.BeforeCreate(tx); err != nil {
		return err
	}
	log.ID = key.ID
	return nil
}
