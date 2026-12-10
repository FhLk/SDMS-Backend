package model

import (
	"github.com/google/uuid"
	"gorm.io/datatypes"
	"time"
)

// Drafts are private working copies, deliberately separate from submissions.
// Removing an assignment cascades to its draft and file reservations.
type SubmissionDraft struct {
	UUIDModel
	AssignmentUUID uuid.UUID      `gorm:"type:uuid;not null;uniqueIndex"`
	TopicUUID      uuid.UUID      `gorm:"type:uuid;not null;uniqueIndex:uq_draft_topic_user,priority:1"`
	UserUUID       uuid.UUID      `gorm:"type:uuid;not null;uniqueIndex:uq_draft_topic_user,priority:2;index"`
	Values         datatypes.JSON `gorm:"type:jsonb;not null;default:'{}'"`
	Revision       int64          `gorm:"not null;check:chk_draft_revision,revision > 0"`
	UpdatedAt      time.Time
	Assignment     TopicAssignee `gorm:"foreignKey:AssignmentUUID;references:UUID;constraint:OnDelete:CASCADE"`
}

// Reserving a staged file prevents upload expiry while its draft exists.
type DraftFile struct {
	FileUUID  uuid.UUID       `gorm:"type:uuid;primaryKey"`
	DraftUUID uuid.UUID       `gorm:"type:uuid;not null;index"`
	File      File            `gorm:"foreignKey:FileUUID;references:UUID;constraint:OnDelete:CASCADE"`
	Draft     SubmissionDraft `gorm:"foreignKey:DraftUUID;references:UUID;constraint:OnDelete:CASCADE"`
}

type Notification struct {
	UUID      uuid.UUID `gorm:"type:uuid;primaryKey;index:idx_notification_user_cursor,priority:2"`
	UserUUID  uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:uq_notification_event,priority:1;index:idx_notification_user_cursor,priority:1"`
	TopicUUID uuid.UUID `gorm:"type:uuid;not null;index"`
	EventKey  string    `gorm:"size:160;not null;uniqueIndex:uq_notification_event,priority:2"`
	Kind      string    `gorm:"size:32;not null;check:chk_notification_kind,kind IN ('assigned','deadline_changed','due_soon','overdue')"`
	DueDate   time.Time `gorm:"type:date;not null"`
	ReadAt    *time.Time
	CreatedAt time.Time
	User      User  `gorm:"foreignKey:UserUUID;references:UUID;constraint:OnDelete:CASCADE"`
	Topic     Topic `gorm:"foreignKey:TopicUUID;references:UUID;constraint:OnDelete:CASCADE"`
}
