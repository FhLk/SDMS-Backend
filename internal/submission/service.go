// Package submission จัดการการส่งคำตอบ การแก้คำตอบ และการผูกไฟล์ staged.
package submission

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/storagecleanup"
	"github.com/FhLk/SDMS-Backend/internal/tenant"
	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	StatusSubmitted = "submitted"
	StatusLate      = "late"
	StatusPending   = "pending"
	StatusOverdue   = "overdue"
)

var (
	ErrTopicNotFound = errors.New("submission topic not found")
	ErrTopicClosed   = errors.New("submission topic is closed")
	ErrNotAssignee   = errors.New("user is not assigned to submission topic")
)

var bangkokLocation = time.FixedZone("Asia/Bangkok", 7*60*60)

type Service struct {
	db    *gorm.DB
	store storagecleanup.Remover
	now   func() time.Time
}

type UpsertInput struct {
	TopicID uuid.UUID `gorm:"column:topic_uuid"`
	UserID  uuid.UUID `gorm:"column:user_uuid"`
	Values  map[string]json.RawMessage
}

type PendingItem struct {
	Topic  model.Topic
	Status string
}

type Detail struct {
	Topic      model.Topic
	Submission *model.Submission
	Files      []model.File
	Status     *string
}

func NewService(db *gorm.DB, store storagecleanup.Remover) *Service {
	return &Service{db: db, store: store, now: time.Now}
}

// ListPending คืนเฉพาะหัวข้อเปิดที่ผู้ใช้มี assignment แต่ยังไม่มี submission
// โดยเรียงกำหนดส่งใกล้สุดก่อนเพื่อใช้บนหน้า "สิ่งที่ต้องส่ง".
func (s *Service) ListPending(ctx context.Context, userID uuid.UUID) ([]PendingItem, error) {
	if userID == uuid.Nil {
		return nil, &ValidationError{Fields: []FieldViolation{{Field: "user_id", Message: "user UUID is required"}}}
	}
	var topics []model.Topic
	err := tenant.Direct(tenant.DB(s.db, ctx)).
		Preload("Division", tenant.Direct).
		Preload("AcademicYear", tenant.Direct).
		Joins("JOIN topic_assignees ON topic_assignees.topic_uuid = topics.uuid AND topic_assignees.user_uuid = ?", userID).
		Joins("JOIN accounts ON accounts.uuid = topic_assignees.user_uuid AND accounts.is_admin = ?", false).
		Where("topics.is_open = ?", true).
		Where("NOT EXISTS (SELECT 1 FROM submissions WHERE submissions.topic_uuid = topics.uuid AND submissions.user_uuid = ?)", userID).
		Order("topics.due_date ASC").
		Order("topics.created_at ASC").
		Order("topics.uuid ASC").
		Find(&topics).Error
	if err != nil {
		return nil, fmt.Errorf("list pending submissions: %w", err)
	}

	now := s.currentTime()
	result := make([]PendingItem, 0, len(topics))
	for _, topic := range topics {
		status := StatusPending
		if dateAfterBangkok(now, topic.DueDate) {
			status = StatusOverdue
		}
		result = append(result, PendingItem{Topic: topic, Status: status})
	}
	return result, nil
}

// GetMine คืนแบบฟอร์มและคำตอบของผู้ใช้ ถ้ายังไม่เคยส่ง Submission จะเป็น nil.
func (s *Service) GetMine(ctx context.Context, topicID, userID uuid.UUID) (Detail, error) {
	if err := validateIdentity(topicID, userID); err != nil {
		return Detail{}, err
	}
	db := tenant.DB(s.db, ctx)
	topic, err := loadSubmissionTopic(db, topicID, false)
	if err != nil {
		return Detail{}, err
	}
	if err := ensureAssigned(db, topicID, userID, false); err != nil {
		return Detail{}, err
	}
	return loadDetail(db, topic, userID)
}

// Upsert สร้างหรือแก้คำตอบใน transaction เดียวกับการผูกไฟล์ staged.
// การแก้ไขจะเปลี่ยนเฉพาะ values/updated_at และคง submitted_at ครั้งแรกไว้เสมอ.
func (s *Service) Upsert(ctx context.Context, input UpsertInput) (Detail, error) {
	if err := validateIdentity(input.TopicID, input.UserID); err != nil {
		return Detail{}, err
	}
	if input.Values == nil {
		return Detail{}, &ValidationError{Fields: []FieldViolation{{Field: "values", Message: "values object is required"}}}
	}

	var detail Detail
	err := storagecleanup.Transaction(ctx, s.db, s.store, "", func(tx *gorm.DB, enqueue storagecleanup.Enqueue) error {
		topic, err := loadSubmissionTopic(tx, input.TopicID, true)
		if err != nil {
			return err
		}
		if !topic.IsOpen {
			return ErrTopicClosed
		}
		// UPDATE lock ของ assignment ทำให้การส่งครั้งแรกพร้อมกันของคนเดียวกันเรียงคิว
		// ก่อนอ่าน submission จึงไม่ชน unique key แล้วกลายเป็น 500.
		if err := ensureAssigned(tx, input.TopicID, input.UserID, true); err != nil {
			return err
		}

		existing, err := findSubmission(tx, input.TopicID, input.UserID, true)
		if err != nil {
			return err
		}
		normalized, references, violations := normalizeSubmissionValues(input.Values, topic.Fields)
		fileViolations, err := validateFileReferences(tx, input, existing, references)
		if err != nil {
			return err
		}
		violations = append(violations, fileViolations...)
		if len(violations) > 0 {
			return &ValidationError{Fields: violations}
		}
		if err := preserveHiddenValues(existing, topic.Fields, normalized); err != nil {
			return err
		}

		encoded, err := json.Marshal(normalized)
		if err != nil {
			return fmt.Errorf("encode submission values: %w", err)
		}
		now := s.currentTime().UTC()
		current := existing
		if current == nil {
			current = &model.Submission{
				TopicID:     input.TopicID,
				UserID:      input.UserID,
				Values:      datatypes.JSON(encoded),
				SubmittedAt: now,
				UpdatedAt:   now,
			}
			if err := tx.Create(current).Error; err != nil {
				return fmt.Errorf("create submission: %w", err)
			}
		} else {
			if err := tenant.TopicChild(tx).Model(current).Updates(map[string]any{
				"values":     datatypes.JSON(encoded),
				"updated_at": now,
			}).Error; err != nil {
				return fmt.Errorf("update submission: %w", err)
			}
			current.Values = datatypes.JSON(encoded)
			current.UpdatedAt = now
		}

		if err := reconcileFiles(tx, enqueue, current, topic.Fields, references); err != nil {
			return err
		}
		if err := tenant.TopicChild(tx).Where("topic_uuid = ? AND user_uuid = ?", input.TopicID, input.UserID).Delete(&model.SubmissionDraft{}).Error; err != nil {
			return fmt.Errorf("clear submitted draft: %w", err)
		}
		loaded, err := loadDetail(tx, topic, input.UserID)
		if err != nil {
			return err
		}
		detail = loaded
		return nil
	})
	if err != nil {
		return Detail{}, err
	}
	return detail, nil
}

func validateIdentity(topicID, userID uuid.UUID) error {
	violations := make([]FieldViolation, 0, 2)
	if topicID == uuid.Nil {
		violations = append(violations, FieldViolation{Field: "topic_id", Message: "topic UUID is required"})
	}
	if userID == uuid.Nil {
		violations = append(violations, FieldViolation{Field: "user_id", Message: "user UUID is required"})
	}
	if len(violations) > 0 {
		return &ValidationError{Fields: violations}
	}
	return nil
}

func loadSubmissionTopic(db *gorm.DB, topicID uuid.UUID, lock bool) (model.Topic, error) {
	var topic model.Topic
	query := tenant.Direct(db)
	if lock {
		query = query.Clauses(clause.Locking{Strength: "SHARE"})
	}
	result := query.
		Preload("Division", tenant.Direct).
		Preload("AcademicYear", tenant.Direct).
		Preload("Fields", func(fields *gorm.DB) *gorm.DB {
			return tenant.TopicChild(fields).Where("hidden_at IS NULL").Order("position, uuid")
		}).
		Preload("Assignees", tenant.TopicChild).
		Where("uuid = ?", topicID).
		Limit(1).
		Find(&topic)
	if result.Error != nil {
		return model.Topic{}, fmt.Errorf("load submission topic: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return model.Topic{}, ErrTopicNotFound
	}
	return topic, nil
}

func ensureAssigned(db *gorm.DB, topicID, userID uuid.UUID, lock bool) error {
	var assignee model.TopicAssignee
	query := tenant.TopicChild(db)
	if lock {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	result := query.Where("topic_uuid = ? AND user_uuid = ?", topicID, userID).
		Where("user_uuid IN (?)", tenant.Direct(db).Model(&model.User{}).Select("uuid").Where("is_admin = ?", false)).
		Limit(1).Find(&assignee)
	if result.Error != nil {
		return fmt.Errorf("find submission assignee: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return ErrNotAssignee
	}
	return nil
}

func findSubmission(db *gorm.DB, topicID, userID uuid.UUID, lock bool) (*model.Submission, error) {
	var submission model.Submission
	query := tenant.TopicChild(db)
	if lock {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	result := query.Where("topic_uuid = ? AND user_uuid = ?", topicID, userID).Limit(1).Find(&submission)
	if result.Error != nil {
		return nil, fmt.Errorf("find my submission: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return nil, nil
	}
	return &submission, nil
}

func loadDetail(db *gorm.DB, topic model.Topic, userID uuid.UUID) (Detail, error) {
	submission, err := findSubmission(db, topic.ID, userID, false)
	if err != nil {
		return Detail{}, err
	}
	if submission == nil {
		return Detail{Topic: topic}, nil
	}
	files := make([]model.File, 0)
	if err := tenant.TopicChild(db).Where("submission_uuid = ? AND status = ?", submission.ID, model.FileAttached).
		Order("field_uuid, position, created_at, uuid").Find(&files).Error; err != nil {
		return Detail{}, fmt.Errorf("list submission files: %w", err)
	}
	status := submissionStatus(submission.SubmittedAt, topic.DueDate)
	return Detail{Topic: topic, Submission: submission, Files: files, Status: &status}, nil
}

func validateFileReferences(db *gorm.DB, input UpsertInput, existing *model.Submission, references []fileReference) ([]FieldViolation, error) {
	if len(references) == 0 {
		return nil, nil
	}
	ids := make([]uuid.UUID, 0, len(references))
	for _, reference := range references {
		ids = append(ids, reference.ID)
	}
	sort.Slice(ids, func(left, right int) bool { return ids[left].String() < ids[right].String() })

	var files []model.File
	if err := tenant.TopicChild(db).Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("uuid IN ?", ids).Order("uuid").Find(&files).Error; err != nil {
		return nil, fmt.Errorf("lock submitted files: %w", err)
	}
	byID := make(map[uuid.UUID]model.File, len(files))
	for _, file := range files {
		byID[file.ID] = file
	}

	violations := make([]FieldViolation, 0)
	seen := make(map[uuid.UUID]string, len(references))
	for _, reference := range references {
		if firstPath, duplicate := seen[reference.ID]; duplicate {
			violations = append(violations, fieldViolation(reference.FieldID, reference.Path, "file is already used at "+firstPath))
			continue
		}
		seen[reference.ID] = reference.Path
		file, exists := byID[reference.ID]
		if !exists || file.UploadedByID != input.UserID || file.TopicID != input.TopicID || file.FieldID != reference.FieldID {
			violations = append(violations, fieldViolation(reference.FieldID, reference.Path, "file is unavailable for this field"))
			continue
		}
		validStaged := file.Status == model.FileStaged && file.SubmissionID == nil
		validAttached := existing != nil && file.Status == model.FileAttached && file.SubmissionID != nil && *file.SubmissionID == existing.ID
		if !validStaged && !validAttached {
			violations = append(violations, fieldViolation(reference.FieldID, reference.Path, "file is unavailable for this submission"))
		}
	}
	return violations, nil
}

func preserveHiddenValues(existing *model.Submission, activeFields []model.TopicField, normalized map[string]json.RawMessage) error {
	if existing == nil || len(existing.Values) == 0 {
		return nil
	}
	var previous map[string]json.RawMessage
	if err := json.Unmarshal(existing.Values, &previous); err != nil {
		return fmt.Errorf("decode existing submission values: %w", err)
	}
	active := make(map[string]struct{}, len(activeFields))
	for _, field := range activeFields {
		active[field.ID.String()] = struct{}{}
	}
	for key, value := range previous {
		if _, isActive := active[key]; !isActive {
			normalized[key] = value
		}
	}
	return nil
}

func reconcileFiles(db *gorm.DB, enqueue storagecleanup.Enqueue, submission *model.Submission, activeFields []model.TopicField, references []fileReference) error {
	currentFiles := make([]model.File, 0)
	if err := tenant.TopicChild(db).Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("submission_uuid = ? AND status = ?", submission.ID, model.FileAttached).
		Order("uuid").Find(&currentFiles).Error; err != nil {
		return fmt.Errorf("lock attached submission files: %w", err)
	}
	requested := make(map[uuid.UUID]fileReference, len(references))
	for _, reference := range references {
		requested[reference.ID] = reference
	}
	active := make(map[uuid.UUID]struct{}, len(activeFields))
	for _, field := range activeFields {
		active[field.ID] = struct{}{}
	}

	// เก็บไฟล์ของช่องที่ซ่อนไว้ จองการลบเฉพาะไฟล์ที่ผู้ใช้เอาออกจากช่องปัจจุบัน
	for _, file := range currentFiles {
		if _, fieldIsActive := active[file.FieldID]; !fieldIsActive {
			continue
		}
		if _, keep := requested[file.ID]; keep {
			continue
		}
		if err := enqueue(file.ObjectKey); err != nil {
			return err
		}
		if err := tenant.TopicChild(db).Model(&model.File{}).Where("uuid = ?", file.ID).
			Update("status", model.FileTrashed).Error; err != nil {
			return fmt.Errorf("mark removed submission file trashed: %w", err)
		}
	}

	for _, reference := range references {
		if err := tenant.TopicChild(db).Model(&model.File{}).Where("uuid = ?", reference.ID).
			Updates(map[string]any{
				"submission_uuid": submission.ID,
				"status":          model.FileAttached,
				"position":        reference.Position,
			}).Error; err != nil {
			return fmt.Errorf("attach submitted file: %w", err)
		}
	}
	return nil
}

func (s *Service) currentTime() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func submissionStatus(submittedAt, dueDate time.Time) string {
	if dateAfterBangkok(submittedAt, dueDate) {
		return StatusLate
	}
	return StatusSubmitted
}

func dateAfterBangkok(value, dueDate time.Time) bool {
	local := value.In(bangkokLocation)
	valueDate := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, bangkokLocation)
	due := time.Date(dueDate.Year(), dueDate.Month(), dueDate.Day(), 0, 0, 0, 0, bangkokLocation)
	return valueDate.After(due)
}
