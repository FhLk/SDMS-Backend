package model

import (
	"github.com/google/uuid"
	"gorm.io/datatypes"
	"time"
)

// Drafts are private working copies, deliberately separate from submissions.
// Removing an assignment cascades to its draft and file reservations.
type SubmissionDraft struct {
	IDModel
	AssignmentID uuid.UUID      `gorm:"type:uuid;not null;uniqueIndex;column:assignment_uuid"`
	TopicID      uuid.UUID      `gorm:"type:uuid;not null;uniqueIndex:uq_draft_topic_user,priority:1;column:topic_uuid"`
	UserID       uuid.UUID      `gorm:"type:uuid;not null;uniqueIndex:uq_draft_topic_user,priority:2;index;column:user_uuid"`
	Values       datatypes.JSON `gorm:"type:jsonb;not null;default:'{}'"`
	Revision     int64          `gorm:"not null;check:chk_draft_revision,revision > 0"`
	UpdatedAt    time.Time
	Assignment   TopicAssignee `gorm:"foreignKey:AssignmentID;references:ID;constraint:OnDelete:CASCADE"`
}

// Reserving a staged file prevents upload expiry while its draft exists.
type DraftFile struct {
	FileID  uuid.UUID       `gorm:"type:uuid;primaryKey;column:file_uuid"`
	DraftID uuid.UUID       `gorm:"type:uuid;not null;index;column:draft_uuid"`
	File    File            `gorm:"foreignKey:FileID;references:ID;constraint:OnDelete:CASCADE"`
	Draft   SubmissionDraft `gorm:"foreignKey:DraftID;references:ID;constraint:OnDelete:CASCADE"`
}

type Notification struct {
	ID        uuid.UUID `gorm:"type:uuid;primaryKey;index:idx_notification_user_cursor,priority:2;column:uuid"`
	UserID    uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:uq_notification_event,priority:1;index:idx_notification_user_cursor,priority:1;column:user_uuid"`
	TopicID   uuid.UUID `gorm:"type:uuid;not null;index;column:topic_uuid"`
	EventKey  string    `gorm:"size:160;not null;uniqueIndex:uq_notification_event,priority:2"`
	Kind      string    `gorm:"size:32;not null;check:chk_notification_kind,kind IN ('assigned','deadline_changed','due_soon','overdue')"`
	DueDate   time.Time `gorm:"type:date;not null"`
	ReadAt    *time.Time
	CreatedAt time.Time
	User      User  `gorm:"foreignKey:UserID;references:ID;constraint:OnDelete:CASCADE"`
	Topic     Topic `gorm:"foreignKey:TopicID;references:ID;constraint:OnDelete:CASCADE"`
}
