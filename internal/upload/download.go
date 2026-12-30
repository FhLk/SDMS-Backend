package upload

import (
	"context"
	"fmt"
	"io"

	"github.com/FhLk/SDMS-Backend/internal/auth"
	"github.com/FhLk/SDMS-Backend/internal/authorization"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/tenant"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// OpenedFile รวม metadata ที่ใช้สร้าง response header กับ stream จาก storage.
// ObjectKey ไม่ถูกส่งออกเป็น JSON จึงไม่เปิดเผยตำแหน่งจริงของ local storage หรือ R2.
type OpenedFile struct {
	File    model.File
	Content io.ReadCloser
}

// Open ตรวจสิทธิ์ด้วยกติกาเดียวกับตารางคำตอบก่อนเปิด stream จาก storage.
// การล็อกแบบ SHARE ทำให้การแก้ submission ไม่สามารถ trash ไฟล์ระหว่างตรวจสิทธิ์และเปิด stream ได้.
func (s *Service) Open(ctx context.Context, fileID uuid.UUID, profile auth.Profile) (OpenedFile, error) {
	if fileID == uuid.Nil {
		return OpenedFile{}, ErrInvalidUpload
	}
	if profile.User.ID == uuid.Nil {
		return OpenedFile{}, ErrFileForbidden
	}

	var opened OpenedFile
	err := tenant.DB(s.db, ctx).Transaction(func(tx *gorm.DB) error {
		var file model.File
		result := tenant.TopicChild(tx).Clauses(clause.Locking{Strength: "SHARE"}).
			Where("uuid = ? AND status IN ?", fileID, []string{model.FileAttached, model.FileStaged}).
			Limit(1).Find(&file)
		if result.Error != nil {
			return fmt.Errorf("find downloadable file: %w", result.Error)
		}
		if result.RowsAffected == 0 {
			return ErrFileNotFound
		}
		if file.Status == model.FileStaged {
			if file.UploadedByID != profile.User.ID {
				return ErrFileNotFound
			}
			var count int64
			if err := tx.Table("draft_files f").Where("d.topic_uuid IN (SELECT uuid FROM topics WHERE school_id=?)", tenant.School(tx)).Joins("JOIN submission_drafts d ON d.uuid=f.draft_uuid").Joins("JOIN topic_assignees a ON a.topic_uuid=d.topic_uuid AND a.user_uuid=d.user_uuid").Where("f.file_uuid=? AND d.user_uuid=?", file.ID, profile.User.ID).Count(&count).Error; err != nil {
				return err
			}
			if count == 0 {
				return ErrFileNotFound
			}
			content, err := s.store.Open(ctx, file.ObjectKey)
			if err != nil {
				return err
			}
			opened = OpenedFile{File: file, Content: content}
			return nil
		}
		if file.SubmissionID == nil {
			return ErrFileNotFound
		}

		var topic model.Topic
		result = tenant.Direct(tx).Clauses(clause.Locking{Strength: "SHARE"}).
			Select("uuid", "division_uuid", "created_by_uuid", "is_secret").
			Where("uuid = ?", file.TopicID).Limit(1).Find(&topic)
		if result.Error != nil {
			return fmt.Errorf("find downloadable file topic: %w", result.Error)
		}
		if result.RowsAffected == 0 {
			return ErrFileNotFound
		}

		var submission model.Submission
		result = tenant.TopicChild(tx).Clauses(clause.Locking{Strength: "SHARE"}).
			Select("uuid", "topic_uuid", "user_uuid").
			Where("uuid = ? AND topic_uuid = ?", *file.SubmissionID, file.TopicID).
			Limit(1).Find(&submission)
		if result.Error != nil {
			return fmt.Errorf("find downloadable file submission: %w", result.Error)
		}
		if result.RowsAffected == 0 {
			return ErrFileNotFound
		}

		if !authorization.CanViewAllTopicSubmissions(profile, topic) && submission.UserID != profile.User.ID {
			return ErrFileForbidden
		}

		content, err := s.store.Open(ctx, file.ObjectKey)
		if err != nil {
			return fmt.Errorf("open downloadable file: %w", err)
		}
		opened = OpenedFile{File: file, Content: content}
		return nil
	})
	if err != nil {
		if opened.Content != nil {
			_ = opened.Content.Close()
		}
		return OpenedFile{}, err
	}
	return opened, nil
}
