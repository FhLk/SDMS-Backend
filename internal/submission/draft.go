package submission

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"time"
)

var ErrDraftConflict = errors.New("draft was changed; reload before saving")

type DraftInput struct {
	UpsertInput
	Revision int64
}
type Draft struct {
	UUID      uuid.UUID       `json:"uuid"`
	Values    json.RawMessage `json:"values"`
	Revision  int64           `json:"revision"`
	UpdatedAt time.Time       `json:"updated_at"`
}

func publicDraft(value model.SubmissionDraft) *Draft {
	return &Draft{value.UUID, json.RawMessage(value.Values), value.Revision, value.UpdatedAt}
}

func (s *Service) GetDraft(ctx context.Context, topicUUID, userUUID uuid.UUID) (*Draft, error) {
	if err := validateIdentity(topicUUID, userUUID); err != nil {
		return nil, err
	}
	var result *Draft
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := loadSubmissionTopic(tx, topicUUID, true); err != nil {
			return err
		}
		if err := ensureAssigned(tx, topicUUID, userUUID, true); err != nil {
			return err
		}
		var value model.SubmissionDraft
		if err := tx.Where("topic_uuid=? AND user_uuid=?", topicUUID, userUUID).Take(&value).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		result = publicDraft(value)
		return nil
	})
	return result, err
}

// SaveDraft allows incomplete required fields, validates supplied values/files,
// and uses a revision check so a stale tab cannot overwrite a newer draft.
func (s *Service) SaveDraft(ctx context.Context, input DraftInput) (*Draft, error) {
	if err := validateIdentity(input.TopicUUID, input.UserUUID); err != nil {
		return nil, err
	}
	if input.Values == nil || input.Revision < 0 {
		return nil, &ValidationError{Fields: []FieldViolation{{Field: "values", Message: "values is required and revision must be non-negative"}}}
	}
	var result *Draft
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		topic, err := loadSubmissionTopic(tx, input.TopicUUID, true)
		if err != nil {
			return err
		}
		if !topic.IsOpen {
			return ErrTopicClosed
		}
		if err := ensureAssigned(tx, input.TopicUUID, input.UserUUID, true); err != nil {
			return err
		}
		var current model.SubmissionDraft
		err = tx.Where("topic_uuid=? AND user_uuid=?", input.TopicUUID, input.UserUUID).Take(&current).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if current.Revision != input.Revision {
			return ErrDraftConflict
		}
		fields := append([]model.TopicField(nil), topic.Fields...)
		for i := range fields {
			fields[i].Required = false
		}
		values, refs, violations := normalizeSubmissionValues(input.Values, fields)
		existing, err := findSubmission(tx, input.TopicUUID, input.UserUUID, true)
		if err != nil {
			return err
		}
		fileErrors, err := validateFileReferences(tx, input.UpsertInput, existing, refs)
		if err != nil {
			return err
		}
		violations = append(violations, fileErrors...)
		if len(violations) > 0 {
			return &ValidationError{Fields: violations}
		}
		encoded, err := json.Marshal(values)
		if err != nil {
			return err
		}
		if current.UUID == uuid.Nil {
			var assignment model.TopicAssignee
			if err := tx.Where("topic_uuid=? AND user_uuid=?", input.TopicUUID, input.UserUUID).Take(&assignment).Error; err != nil {
				return err
			}
			current = model.SubmissionDraft{AssignmentUUID: assignment.UUID, TopicUUID: input.TopicUUID, UserUUID: input.UserUUID, Values: datatypes.JSON(encoded), Revision: 1, UpdatedAt: s.currentTime().UTC()}
			if err := tx.Create(&current).Error; err != nil {
				return err
			}
		} else {
			current.Values = datatypes.JSON(encoded)
			current.Revision++
			current.UpdatedAt = s.currentTime().UTC()
			if err := tx.Model(&current).Select("values", "revision", "updated_at").Updates(&current).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("draft_uuid=?", current.UUID).Delete(&model.DraftFile{}).Error; err != nil {
			return err
		}
		for _, ref := range refs {
			var file model.File
			if err := tx.Select("uuid", "status").Where("uuid=?", ref.UUID).Take(&file).Error; err != nil {
				return err
			}
			if file.Status == model.FileStaged {
				if err := tx.Create(&model.DraftFile{FileUUID: ref.UUID, DraftUUID: current.UUID}).Error; err != nil {
					return err
				}
			}
		}
		result = publicDraft(current)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("save draft: %w", err)
	}
	return result, nil
}

func (s *Service) DeleteDraft(ctx context.Context, topicUUID, userUUID uuid.UUID) error {
	if err := validateIdentity(topicUUID, userUUID); err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := loadSubmissionTopic(tx, topicUUID, true); err != nil {
			return err
		}
		if err := ensureAssigned(tx, topicUUID, userUUID, true); err != nil {
			return err
		}
		return tx.Where("topic_uuid=? AND user_uuid=?", topicUUID, userUUID).Delete(&model.SubmissionDraft{}).Error
	})
}
