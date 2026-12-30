// Package model: GORM models ของ SDMS — ตรงกับพจนานุกรมข้อมูล
package model

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// IDModel gives every application table the same UUIDv7 primary key.
// UUIDv7 keeps newly inserted keys time-ordered, which is friendlier to the
// PostgreSQL B-tree primary-key index than fully random UUIDv4 values.
type IDModel struct {
	ID uuid.UUID `gorm:"type:uuid;primaryKey;column:uuid" json:"id"`
}

// BeforeCreate generates a UUIDv7 unless a migration or caller supplied one.
// The hook is promoted to every model that embeds IDModel.
func (m *IDModel) BeforeCreate(_ *gorm.DB) error {
	if m.ID != uuid.Nil {
		return nil
	}

	generated, err := uuid.NewV7()
	if err != nil {
		return err
	}
	m.ID = generated
	return nil
}

// ประเภทช่องในฟอร์ม
const (
	FieldText        = "text"        // ข้อความ
	FieldPara        = "para"        // ข้อความยาว
	FieldNum         = "num"         // ตัวเลข
	FieldDate        = "date"        // วันที่
	FieldChoice      = "choice"      // เลือกข้อเดียว
	FieldMultiChoice = "multichoice" // เลือกได้หลายข้อ
	FieldFile        = "file"        // ไฟล์
	FieldLink        = "link"        // ลิงก์ภายนอก
)

// สถานะไฟล์
const (
	FileStaged   = "staged"   // อัปโหลดแล้ว ยังไม่ได้ผูกกับคำตอบ
	FileAttached = "attached" // ผูกกับคำตอบแล้ว
	FileTrashed  = "trashed"  // เอาออกแล้ว อาจอยู่ระหว่างรอลบ object จาก storage
)

// User บุคลากร 1 คน — ไม่ลบจริง ใช้ DeactivatedAt แทน
type User struct {
	SchoolID uuid.UUID `gorm:"type:uuid;not null;index:idx_accounts_school" json:"-"`
	IDModel
	Username     string `gorm:"size:32;not null;uniqueIndex;check:chk_accounts_username,username ~ '^[a-z0-9._-]{3,32}$'"`
	PasswordHash string `gorm:"not null" json:"-"`
	AvatarKey    string `gorm:"not null;default:'';index:idx_accounts_avatar_key,where:avatar_key <> ''" json:"-"`
	Prefix       string `gorm:"size:30;not null;default:''"`
	FirstName    string `gorm:"size:120;not null"`
	LastName     string `gorm:"size:120;not null;default:''"`
	// FullName is a transitional, non-persistent field for internal callers that
	// still construct User values with a display name. New code stores the three
	// name components above and uses DisplayName when rendering a name.
	FullName      string     `gorm:"-" json:"-"`
	IsExec        bool       `gorm:"not null;default:false"`
	IsAdmin       bool       `gorm:"not null;default:false"`
	DeactivatedAt *time.Time `gorm:"index"`
	CreatedAt     time.Time
	UpdatedAt     time.Time

	// Divisions is derived at read time. Every active account belongs to every
	// division, so no per-user membership rows are persisted.
	Divisions []Division `gorm:"-"`
}

// TableName keeps the domain model named User while storing accounts in the
// explicitly named database table.
func (User) TableName() string {
	return "accounts"
}

// Division ฝ่าย 4 ฝ่าย — หัวหน้าฝ่ายละ 1 คน และ 1 คนเป็นหัวหน้าได้ฝ่ายเดียว
type Division struct {
	SchoolID uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:uq_divisions_school_code,priority:1" json:"-"`
	IDModel
	Code       string     `gorm:"size:8;not null;uniqueIndex:uq_divisions_school_code,priority:2"` // aca | bud | per | gen
	Name       string     `gorm:"size:120;not null"`
	ShortName  string     `gorm:"size:60;not null"`
	SortOrder  int16      `gorm:"not null"`
	HeadUserID *uuid.UUID `gorm:"type:uuid;uniqueIndex;column:head_user_uuid"`

	HeadUser *User `gorm:"foreignKey:HeadUserID;references:ID;constraint:OnDelete:SET NULL"`
}

// AcademicYear ปีการศึกษา (พ.ศ.) — ปีปัจจุบันมีได้ปีเดียว
type AcademicYear struct {
	SchoolID uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:uq_academic_years_school_year,priority:1;uniqueIndex:uq_academic_years_school_current,where:is_current" json:"-"`
	IDModel
	Year            int16 `gorm:"type:smallint;not null;uniqueIndex:uq_academic_years_school_year,priority:2"` // เช่น 2569
	IsCurrent       bool  `gorm:"not null;default:false"`
	CurrentSemester int16 `gorm:"not null;default:1;check:chk_academic_years_semester,current_semester IN (1,2)"`
	CreatedAt       time.Time

	Topics []Topic `gorm:"foreignKey:AcademicYearID;references:ID;constraint:OnDelete:RESTRICT"`
}

// Topic หัวข้อที่หัวหน้าฝ่ายเปิดรับ
type Topic struct {
	SchoolID uuid.UUID `gorm:"type:uuid;not null;index:idx_topics_school_division_year,priority:1" json:"-"`
	IDModel
	DivisionID     uuid.UUID `gorm:"type:uuid;not null;index:idx_topics_school_division_year,priority:2;column:division_uuid"`
	AcademicYearID uuid.UUID `gorm:"type:uuid;not null;index;index:idx_topics_school_division_year,priority:3;column:academic_year_uuid"`
	Semester       int16     `gorm:"not null;check:chk_topics_semester,semester IN (1,2)"`
	Title          string    `gorm:"size:200;not null"`
	DueDate        time.Time `gorm:"type:date;not null;index"`
	IsOpen         bool      `gorm:"not null;default:true"`
	IsSecret       bool      `gorm:"not null;default:false"`
	CreatedByID    uuid.UUID `gorm:"type:uuid;not null;index;column:created_by_uuid"`
	ClosedAt       *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time

	Division     Division        `gorm:"foreignKey:DivisionID;references:ID;constraint:OnDelete:RESTRICT"`
	AcademicYear AcademicYear    `gorm:"foreignKey:AcademicYearID;references:ID;constraint:OnDelete:RESTRICT"`
	CreatedBy    User            `gorm:"foreignKey:CreatedByID;references:ID;constraint:OnDelete:RESTRICT"`
	Fields       []TopicField    `gorm:"constraint:OnDelete:CASCADE"`
	Assignees    []TopicAssignee `gorm:"constraint:OnDelete:CASCADE"`
}

// TopicField ช่องในฟอร์มของหัวข้อ — ช่องที่มีคำตอบแล้วถูก "ลบ" = ตั้ง HiddenAt
type TopicField struct {
	IDModel
	TopicID   uuid.UUID      `gorm:"type:uuid;not null;index;column:topic_uuid"`
	Position  int16          `gorm:"not null"`
	Type      string         `gorm:"type:text;not null;check:chk_topic_fields_type,type IN ('text','para','num','date','choice','multichoice','file','link')"`
	Label     string         `gorm:"size:120;not null"`
	Required  bool           `gorm:"not null;default:true"`
	Options   datatypes.JSON `gorm:"type:jsonb;not null;default:'[]'"` // choice และ multichoice เช่น ["ม.1","ม.2"]
	HiddenAt  *time.Time
	CreatedAt time.Time
}

// TopicAssignee รายชื่อผู้ต้องส่งของหัวข้อ ซึ่งผู้มีสิทธิ์จัดการแก้ไขได้ก่อนบุคคลนั้นส่งคำตอบ
type TopicAssignee struct {
	IDModel
	TopicID uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:uq_topic_assignees_topic_user,priority:1;column:topic_uuid"`
	UserID  uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:uq_topic_assignees_topic_user,priority:2;index;column:user_uuid"`

	User User `gorm:"foreignKey:UserID;references:ID;constraint:OnDelete:RESTRICT"`
}

// Submission คำตอบ 1 ชุด ต่อ 1 คน ต่อ 1 หัวข้อ
type Submission struct {
	IDModel
	TopicID     uuid.UUID      `gorm:"type:uuid;not null;uniqueIndex:uq_submissions_topic_user,priority:1;column:topic_uuid"`
	UserID      uuid.UUID      `gorm:"type:uuid;not null;uniqueIndex:uq_submissions_topic_user,priority:2;index;column:user_uuid"`
	Values      datatypes.JSON `gorm:"type:jsonb;not null;default:'{}'"` // {"<field_uuid>": ค่า}
	SubmittedAt time.Time      `gorm:"not null"`                         // ส่งครั้งแรก — ใช้ตัดสิน "ช้า"
	UpdatedAt   time.Time

	Topic Topic  `gorm:"foreignKey:TopicID;references:ID;constraint:OnDelete:RESTRICT"`
	User  User   `gorm:"foreignKey:UserID;references:ID;constraint:OnDelete:RESTRICT"`
	Files []File `gorm:"constraint:OnDelete:SET NULL"`
}

// File ไฟล์ 1 ไฟล์ ตัว object อยู่ใน Cloudflare R2 หรือ local storage.
type File struct {
	IDModel
	TopicID      uuid.UUID  `gorm:"type:uuid;not null;index;column:topic_uuid"`
	FieldID      uuid.UUID  `gorm:"type:uuid;not null;index;column:field_uuid"`
	SubmissionID *uuid.UUID `gorm:"type:uuid;index;column:submission_uuid"`
	UploadedByID uuid.UUID  `gorm:"type:uuid;not null;index;column:uploaded_by_uuid"`
	ObjectKey    string     `gorm:"size:512;not null;index:idx_files_live_object_key,where:status <> 'trashed'"`
	OriginalName string     `gorm:"size:255;not null"`
	MimeType     string     `gorm:"size:120;not null"`
	SizeBytes    int64      `gorm:"not null;check:chk_files_size,size_bytes BETWEEN 1 AND 52428800"`
	Status       string     `gorm:"size:10;not null;default:'staged';index;check:chk_files_status,status IN ('staged','attached','trashed')"`
	Position     int16      `gorm:"not null;default:0"`
	CreatedAt    time.Time

	Topic      Topic      `gorm:"foreignKey:TopicID;references:ID;constraint:OnDelete:CASCADE"`
	Field      TopicField `gorm:"foreignKey:FieldID;references:ID;constraint:OnDelete:CASCADE"`
	UploadedBy User       `gorm:"foreignKey:UploadedByID;references:ID;constraint:OnDelete:RESTRICT"`
}

// StorageDeletion survives removal of the file metadata and also covers avatars.
type StorageDeletion struct {
	SchoolID uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:uq_storage_deletions_school_key,priority:1;index:idx_storage_school_retry,priority:1" json:"-"`
	IDModel
	ObjectKey   string    `gorm:"not null;uniqueIndex:uq_storage_deletions_school_key,priority:2;check:object_key <> ''" json:"-"`
	Attempts    int       `gorm:"not null;default:0"`
	NextRetryAt time.Time `gorm:"not null;default:CURRENT_TIMESTAMP;index:idx_storage_school_retry,priority:2"`
	CreatedAt   time.Time `gorm:"not null"`
}

// Session การเข้าสู่ระบบ 1 ครั้ง — cookie เก็บ token, ตารางเก็บแค่ hash
type Session struct {
	IDModel
	TokenHash  string    `gorm:"size:64;not null;uniqueIndex"` // sha256 (hex) ของ token
	UserID     uuid.UUID `gorm:"type:uuid;not null;index;column:user_uuid"`
	ExpiresAt  time.Time `gorm:"not null;index"`
	LastSeenAt time.Time `gorm:"not null"`
	IP         string    `gorm:"size:45"`
	UserAgent  string    `gorm:"size:300"`
	CreatedAt  time.Time

	User User `gorm:"foreignKey:UserID;references:ID;constraint:OnDelete:CASCADE"`
}
