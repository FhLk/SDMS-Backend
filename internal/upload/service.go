package upload

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/storagecleanup"
	"github.com/FhLk/SDMS-Backend/internal/tenant"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	MaxFileSize       int64 = 50 * 1024 * 1024
	cleanupBatchLimit       = 100
)

var (
	ErrTopicNotFound = errors.New("upload topic not found")
	ErrTopicClosed   = errors.New("upload topic is closed")
	ErrFieldNotFound = errors.New("upload field not found")
	ErrFieldNotFile  = errors.New("upload field does not accept files")
	ErrNotAssignee   = errors.New("user is not assigned to topic")
	ErrFileNotFound  = errors.New("uploaded file not found")
	ErrFileForbidden = errors.New("uploaded file belongs to another user")
	ErrFileAttached  = errors.New("attached file cannot be deleted from upload endpoint")
	ErrFileInDraft   = errors.New("remove file from its draft before deleting it")
	ErrFileTooLarge  = errors.New("uploaded file exceeds 50 MiB")
	ErrFileEmpty     = errors.New("uploaded file is empty")
	ErrInvalidUpload = errors.New("invalid upload input")
)

type UploadInput struct {
	TopicID      uuid.UUID `gorm:"column:topic_uuid"`
	FieldID      uuid.UUID `gorm:"column:field_uuid"`
	UploadedByID uuid.UUID `gorm:"column:uploaded_by_uuid"`
	OriginalName string
	MimeType     string
	SizeHint     int64
	Content      io.Reader
}

type Service struct {
	db        *gorm.DB
	store     ObjectStore
	stagedTTL time.Duration
	now       func() time.Time
}

func NewService(db *gorm.DB, store ObjectStore, stagedTTL time.Duration) *Service {
	return &Service{db: db, store: store, stagedTTL: stagedTTL, now: time.Now}
}

// Upload ตรวจสิทธิ์และปลายทางก่อนส่ง stream ไป storage จากนั้นบันทึก metadata แบบ staged.
// เมื่อปฏิเสธไฟล์ก่อน commit จะนำ object ใหม่เข้าคิวลบแยกจาก transaction ที่ล้มเหลว.
func (s *Service) Upload(ctx context.Context, input UploadInput) (model.File, error) {
	input.OriginalName = cleanOriginalName(input.OriginalName)
	input.MimeType = strings.TrimSpace(input.MimeType)
	if input.MimeType == "" {
		input.MimeType = "application/octet-stream"
	}
	if err := validateUploadInput(input); err != nil {
		return model.File{}, err
	}

	target, err := s.loadTarget(ctx, input.TopicID, input.FieldID, input.UploadedByID)
	if err != nil {
		return model.File{}, err
	}
	folderID, err := s.ensureFolderHierarchy(ctx, &target)
	if err != nil {
		return model.File{}, err
	}

	fileID, err := uuid.NewV7()
	if err != nil {
		return model.File{}, fmt.Errorf("generate upload UUID: %w", err)
	}
	stagedContent, actualSize, err := spoolUpload(input.Content)
	if err != nil {
		return model.File{}, err
	}
	defer func() {
		_ = stagedContent.Close()
		_ = os.Remove(stagedContent.Name())
	}()

	storageName := fileID.String() + safeExtension(input.OriginalName)
	objectKey, err := s.store.Put(ctx, folderID, storageName, input.MimeType, actualSize, stagedContent)
	if err != nil {
		return model.File{}, err
	}

	result := model.File{
		IDModel:      model.IDModel{ID: fileID},
		TopicID:      input.TopicID,
		FieldID:      input.FieldID,
		UploadedByID: input.UploadedByID,
		ObjectKey:    objectKey,
		OriginalName: input.OriginalName,
		MimeType:     input.MimeType,
		SizeBytes:    actualSize,
		Status:       model.FileStaged,
	}
	// ตรวจสถานะซ้ำใน transaction ป้องกันหัวข้อปิดหรือ field ถูกซ่อนระหว่าง upload ไป storage.
	err = storagecleanup.Transaction(ctx, s.db, s.store, objectKey, func(tx *gorm.DB, _ storagecleanup.Enqueue) error {
		if err := validateTarget(tx, input.TopicID, input.FieldID, input.UploadedByID, true); err != nil {
			return err
		}
		if err := tx.Create(&result).Error; err != nil {
			return fmt.Errorf("create uploaded file metadata: %w", err)
		}
		return nil
	})
	if err != nil {
		return model.File{}, err
	}
	return result, nil
}

// Delete ใช้ row lock กัน BE-12 นำไฟล์ไป attach พร้อมกับการลบไฟล์ staged.
func (s *Service) Delete(ctx context.Context, fileID, userID uuid.UUID) error {
	if fileID == uuid.Nil || userID == uuid.Nil {
		return ErrInvalidUpload
	}
	return storagecleanup.Transaction(ctx, s.db, s.store, "", func(tx *gorm.DB, enqueue storagecleanup.Enqueue) error {
		var file model.File
		query := tenant.TopicChild(tx).Clauses(clause.Locking{Strength: "UPDATE"}).Where("uuid = ?", fileID).Limit(1).Find(&file)
		if query.Error != nil {
			return fmt.Errorf("find uploaded file: %w", query.Error)
		}
		if query.RowsAffected == 0 {
			return ErrFileNotFound
		}
		if file.UploadedByID != userID {
			return ErrFileForbidden
		}
		switch file.Status {
		case model.FileTrashed:
			return nil
		case model.FileAttached:
			return ErrFileAttached
		case model.FileStaged:
			var reserved int64
			if err := tenant.DraftFile(tx).Model(&model.DraftFile{}).Where("file_uuid = ?", file.ID).Count(&reserved).Error; err != nil {
				return err
			}
			if reserved > 0 {
				return ErrFileInDraft
			}
			if err := enqueue(file.ObjectKey); err != nil {
				return err
			}
			if err := tenant.TopicChild(tx).Model(&file).Update("status", model.FileTrashed).Error; err != nil {
				return fmt.Errorf("mark uploaded file trashed: %w", err)
			}
			return nil
		default:
			return fmt.Errorf("unknown file status %q", file.Status)
		}
	})
}

// CleanupDeletions resumes committed deletions after outages or restarts.
func (s *Service) CleanupDeletions(ctx context.Context) (int, error) {
	return s.eachSchool(ctx, func(ctx context.Context) (int, error) {
		return storagecleanup.Drain(ctx, s.db, s.store, cleanupBatchLimit)
	})
}

// CleanupExpired marks expired, unreserved uploads and queues their objects.
// จำกัดจำนวนต่อรอบเพื่อไม่ให้ process cleanup ยึด connection เป็นเวลานานเกินไป.
func (s *Service) CleanupExpired(ctx context.Context) (int, error) {
	return s.eachSchool(ctx, s.cleanupExpired)
}

// Maintenance has no browser session. Scope each pass to one school, continuing
// with the remaining schools when a storage provider is unavailable.
func (s *Service) eachSchool(ctx context.Context, run func(context.Context) (int, error)) (int, error) {
	if tenant.ID(ctx) != uuid.Nil {
		return run(ctx)
	}
	var ids []uuid.UUID
	if err := s.db.WithContext(ctx).Model(&model.School{}).Pluck("id", &ids).Error; err != nil {
		return 0, err
	}
	var total int
	var failures []error
	for _, id := range ids {
		if ctx.Err() != nil {
			return total, ctx.Err()
		}
		count, err := run(tenant.WithSchool(ctx, id))
		total += count
		if err != nil {
			failures = append(failures, err)
		}
	}
	return total, errors.Join(failures...)
}

func (s *Service) cleanupExpired(ctx context.Context) (int, error) {
	cutoff := s.now().UTC().Add(-s.stagedTTL)
	cleaned := 0
	for cleaned < cleanupBatchLimit {
		found, err := s.cleanupOne(ctx, cutoff)
		if err != nil {
			return cleaned, err
		}
		if !found {
			break
		}
		cleaned++
	}
	return cleaned, nil
}

func (s *Service) cleanupOne(ctx context.Context, cutoff time.Time) (bool, error) {
	found := false
	err := storagecleanup.Transaction(ctx, s.db, nil, "", func(tx *gorm.DB, enqueue storagecleanup.Enqueue) error {
		var file model.File
		query := tenant.TopicChild(tx).Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("status = ? AND created_at < ?", model.FileStaged, cutoff).
			Where("NOT EXISTS (SELECT 1 FROM draft_files d WHERE d.file_uuid = files.uuid)").
			Order("created_at, uuid").Limit(1).Find(&file)
		if query.Error != nil {
			return fmt.Errorf("find expired staged upload: %w", query.Error)
		}
		if query.RowsAffected == 0 {
			return nil
		}
		// A draft may have committed after the candidate query took its
		// snapshot but before we locked the file. Recheck under that lock.
		update := tenant.TopicChild(tx).Model(&file).
			Where("NOT EXISTS (SELECT 1 FROM draft_files WHERE file_uuid = ?)", file.ID).
			Update("status", model.FileTrashed)
		if update.Error != nil {
			return fmt.Errorf("mark expired upload trashed: %w", update.Error)
		}
		if update.RowsAffected == 0 {
			return nil
		}
		found = true
		return enqueue(file.ObjectKey)
	})
	return found, err
}

type uploadTarget struct {
	topic model.Topic
}

func (s *Service) loadTarget(ctx context.Context, topicID, fieldID, userID uuid.UUID) (uploadTarget, error) {
	if topicID == uuid.Nil || fieldID == uuid.Nil || userID == uuid.Nil {
		return uploadTarget{}, ErrInvalidUpload
	}
	var topic model.Topic
	query := tenant.Direct(tenant.DB(s.db, ctx)).
		Preload("AcademicYear", tenant.Direct).Preload("Division", tenant.Direct).
		Where("uuid = ?", topicID).Limit(1).Find(&topic)
	if query.Error != nil {
		return uploadTarget{}, fmt.Errorf("find upload topic: %w", query.Error)
	}
	if query.RowsAffected == 0 {
		return uploadTarget{}, ErrTopicNotFound
	}
	if err := validateTarget(tenant.DB(s.db, ctx), topicID, fieldID, userID, false); err != nil {
		return uploadTarget{}, err
	}
	return uploadTarget{topic: topic}, nil
}

func validateTarget(db *gorm.DB, topicID, fieldID, userID uuid.UUID, lock bool) error {
	var topic model.Topic
	query := tenant.Direct(db)
	if lock {
		query = query.Clauses(clause.Locking{Strength: "SHARE"})
	}
	result := query.Select("uuid", "is_open").Where("uuid = ?", topicID).Limit(1).Find(&topic)
	if result.Error != nil {
		return fmt.Errorf("validate upload topic: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return ErrTopicNotFound
	}
	if !topic.IsOpen {
		return ErrTopicClosed
	}

	var field model.TopicField
	result = tenant.TopicChild(db).Select("uuid", "type", "hidden_at").
		Where("uuid = ? AND topic_uuid = ?", fieldID, topicID).Limit(1).Find(&field)
	if result.Error != nil {
		return fmt.Errorf("validate upload field: %w", result.Error)
	}
	if result.RowsAffected == 0 || field.HiddenAt != nil {
		return ErrFieldNotFound
	}
	if field.Type != model.FieldFile {
		return ErrFieldNotFile
	}

	var assigneeCount int64
	if err := tenant.TopicChild(db).Model(&model.TopicAssignee{}).
		Where("topic_uuid = ? AND user_uuid = ?", topicID, userID).
		Where("user_uuid IN (?)", tenant.Direct(db).Model(&model.User{}).Select("uuid").Where("is_admin = ?", false)).
		Count(&assigneeCount).Error; err != nil {
		return fmt.Errorf("validate upload assignee: %w", err)
	}
	if assigneeCount == 0 {
		return ErrNotAssignee
	}
	return nil
}

func (s *Service) ensureFolderHierarchy(ctx context.Context, target *uploadTarget) (string, error) {
	yearName := strconv.Itoa(int(target.topic.AcademicYear.Year))
	yearID, err := s.store.EnsureFolder(ctx, s.store.RootID(), yearName)
	if err != nil {
		return "", err
	}
	divisionID, err := s.store.EnsureFolder(ctx, yearID, target.topic.Division.Code)
	if err != nil {
		return "", err
	}
	// ใช้ UUID เป็น prefix ของหัวข้อเพื่อให้คงที่แม้เปลี่ยนชื่อ และไม่ชนกับหัวข้อชื่อซ้ำ.
	return s.store.EnsureFolder(ctx, divisionID, target.topic.ID.String())
}

func validateUploadInput(input UploadInput) error {
	if input.TopicID == uuid.Nil || input.FieldID == uuid.Nil || input.UploadedByID == uuid.Nil || input.Content == nil {
		return ErrInvalidUpload
	}
	if input.OriginalName == "" || utf8.RuneCountInString(input.OriginalName) > 255 {
		return ErrInvalidUpload
	}
	if utf8.RuneCountInString(input.MimeType) > 120 {
		return ErrInvalidUpload
	}
	if input.SizeHint > MaxFileSize {
		return ErrFileTooLarge
	}
	if input.SizeHint == 0 {
		return ErrFileEmpty
	}
	return nil
}

func cleanOriginalName(value string) string {
	// แปลง backslash ก่อนใช้ path.Base เพื่อรองรับชื่อจากทั้ง Windows และ Unix client.
	return strings.TrimSpace(path.Base(strings.ReplaceAll(value, `\`, "/")))
}

func safeExtension(filename string) string {
	extension := strings.ToLower(path.Ext(filename))
	if len(extension) < 2 || len(extension) > 16 {
		return ""
	}
	for _, char := range extension[1:] {
		if !unicode.IsLetter(char) && !unicode.IsDigit(char) {
			return ""
		}
	}
	return extension
}

func spoolUpload(content io.Reader) (*os.File, int64, error) {
	temporary, err := os.CreateTemp("", "sdms-upload-*")
	if err != nil {
		return nil, 0, fmt.Errorf("create temporary upload: %w", err)
	}
	cleanup := func() {
		_ = temporary.Close()
		_ = os.Remove(temporary.Name())
	}

	// พักไฟล์ไม่เกิน limit+1 ลงไฟล์ชั่วคราว เพื่อรู้ขนาดจริงและให้ AWS SDK retry stream ได้.
	size, err := io.Copy(temporary, io.LimitReader(content, MaxFileSize+1))
	if err != nil {
		cleanup()
		return nil, 0, fmt.Errorf("stage uploaded file: %w", err)
	}
	if size > MaxFileSize {
		cleanup()
		return nil, 0, ErrFileTooLarge
	}
	if size == 0 {
		cleanup()
		return nil, 0, ErrFileEmpty
	}
	if _, err := temporary.Seek(0, io.SeekStart); err != nil {
		cleanup()
		return nil, 0, fmt.Errorf("rewind temporary upload: %w", err)
	}
	return temporary, size, nil
}
