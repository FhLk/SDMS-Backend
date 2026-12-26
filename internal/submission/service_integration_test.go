package submission

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/topic"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestSubmissionServiceWithPostgreSQL(t *testing.T) {
	dsn := os.Getenv("SDMS_INTEGRATION_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SDMS_INTEGRATION_DATABASE_URL to run the PostgreSQL integration test")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("open PostgreSQL: %v", err)
	}
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatalf("begin transaction: %v", tx.Error)
	}
	// fixture ของ BE-12 อยู่ใน outer transaction และถูก rollback ทั้งหมดเมื่อ test จบ.
	t.Cleanup(func() { _ = tx.Rollback().Error })

	var division model.Division
	if err := tx.Order("sort_order, code").First(&division).Error; err != nil {
		t.Fatalf("find division: %v", err)
	}
	suffix := uuid.NewString()[:8]
	users := []model.User{
		{Username: "be12.creator." + suffix, PasswordHash: "hash", FullName: "ผู้สร้าง BE-12"},
		{Username: "be12.assignee." + suffix, PasswordHash: "hash", FullName: "ผู้ส่ง BE-12"},
		{Username: "be12.outsider." + suffix, PasswordHash: "hash", FullName: "คนนอก BE-12"},
	}
	if err := tx.Create(&users).Error; err != nil {
		t.Fatalf("create users: %v", err)
	}

	topicService := topic.NewService(tx)
	assigneeIDs := []uuid.UUID{users[0].ID, users[1].ID}
	createdTopic, err := topicService.Create(context.Background(), topic.CreateInput{
		DivisionID:  division.ID,
		CreatedByID: users[0].ID,
		Title:       "แบบส่ง BE-12 " + suffix,
		DueDate:     "2026-10-12",
		Fields: []topic.FieldInput{
			{Position: 1, Type: model.FieldText, Label: "ชื่อกิจกรรม", Required: true},
			{Position: 2, Type: model.FieldNum, Label: "จำนวน", Required: true},
			{Position: 3, Type: model.FieldChoice, Label: "ระดับ", Required: true, Options: []string{"ม.1", "ม.2"}},
			{Position: 4, Type: model.FieldFile, Label: "หลักฐาน", Required: true},
			{Position: 5, Type: model.FieldPara, Label: "หมายเหตุ", Required: false},
		},
		AssigneeIDs: &assigneeIDs,
	})
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	fileField := createdTopic.Fields[3]
	files := []model.File{
		newStagedFile(createdTopic.ID, fileField.ID, users[1].ID, "be12/file-1.pdf", "one.pdf"),
		newStagedFile(createdTopic.ID, fileField.ID, users[1].ID, "be12/file-2.pdf", "two.pdf"),
	}
	if err := tx.Create(&files).Error; err != nil {
		t.Fatalf("create staged files: %v", err)
	}

	store := &recordingRemover{removed: make(map[string]bool)}
	service := NewService(tx, store)
	firstNow := time.Date(2026, time.October, 13, 3, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return firstNow }

	pending, err := service.ListPending(context.Background(), users[1].ID)
	if err != nil {
		t.Fatalf("ListPending() error = %v", err)
	}
	if len(pending) != 1 || pending[0].Topic.ID != createdTopic.ID || pending[0].Status != StatusOverdue {
		t.Fatalf("pending = %+v", pending)
	}
	before, err := service.GetMine(context.Background(), createdTopic.ID, users[1].ID)
	if err != nil || before.Submission != nil {
		t.Fatalf("GetMine(before) = %+v, %v", before, err)
	}

	_, err = service.Upsert(context.Background(), UpsertInput{
		TopicID: createdTopic.ID,
		UserID:  users[1].ID,
		Values:  map[string]json.RawMessage{},
	})
	var validationErr *ValidationError
	if !errors.As(err, &validationErr) || len(validationErr.Fields) != 4 {
		t.Fatalf("Upsert(invalid) error = %#v, want four required-field violations", err)
	}

	firstValues := validIntegrationValues(createdTopic.Fields, files[0].ID, "กิจกรรมแรก", "หมายเหตุเดิม")
	created, err := service.Upsert(context.Background(), UpsertInput{
		TopicID: createdTopic.ID,
		UserID:  users[1].ID,
		Values:  firstValues,
	})
	if err != nil {
		t.Fatalf("Upsert(create) error = %v", err)
	}
	if created.Submission == nil || created.Status == nil || *created.Status != StatusLate {
		t.Fatalf("created detail = %+v", created)
	}
	firstSubmissionID := created.Submission.ID
	firstSubmittedAt := created.Submission.SubmittedAt
	assertFileState(t, tx, files[0].ID, model.FileAttached, &firstSubmissionID)

	pending, err = service.ListPending(context.Background(), users[1].ID)
	if err != nil || len(pending) != 0 {
		t.Fatalf("ListPending(after submit) = %+v, %v", pending, err)
	}

	// จำลองหัวหน้าลบช่อง optional หลังมีคำตอบ ช่องนี้ต้องถูกเก็บเป็น hidden value
	// เมื่อผู้ใช้แก้คำตอบโดยส่งเฉพาะช่องที่ยังแสดงอยู่.
	hiddenField := createdTopic.Fields[4]
	hiddenAt := firstNow.Add(time.Hour)
	if err := tx.Model(&model.TopicField{}).Where("uuid = ?", hiddenField.ID).Update("hidden_at", hiddenAt).Error; err != nil {
		t.Fatalf("hide answered field: %v", err)
	}
	secondNow := firstNow.Add(2 * time.Hour)
	service.now = func() time.Time { return secondNow }
	secondValues := validIntegrationValues(createdTopic.Fields[:4], files[1].ID, "กิจกรรมแก้ไข", "")
	updated, err := service.Upsert(context.Background(), UpsertInput{
		TopicID: createdTopic.ID,
		UserID:  users[1].ID,
		Values:  secondValues,
	})
	if err != nil {
		t.Fatalf("Upsert(update) error = %v", err)
	}
	if updated.Submission == nil || updated.Submission.ID != firstSubmissionID || !updated.Submission.SubmittedAt.Equal(firstSubmittedAt) {
		t.Fatalf("updated submission identity/time = %+v", updated.Submission)
	}
	var updatedValues map[string]json.RawMessage
	if err := json.Unmarshal(updated.Submission.Values, &updatedValues); err != nil {
		t.Fatalf("decode updated values: %v", err)
	}
	if got := string(updatedValues[hiddenField.ID.String()]); got != `"หมายเหตุเดิม"` {
		t.Fatalf("hidden value = %s, want preserved old value", got)
	}
	assertFileState(t, tx, files[0].ID, model.FileTrashed, &firstSubmissionID)
	assertFileState(t, tx, files[1].ID, model.FileAttached, &firstSubmissionID)
	if store.wasRemoved(files[0].ObjectKey) {
		t.Fatal("removed object deleted before the outer transaction committed")
	}
	var job model.StorageDeletion
	if err := tx.Where("object_key = ?", files[0].ObjectKey).Take(&job).Error; err != nil || job.Attempts != 0 {
		t.Fatalf("expected unprocessed deletion inside the transaction: %+v, %v", job, err)
	}

	if _, err := service.GetMine(context.Background(), createdTopic.ID, users[2].ID); !errors.Is(err, ErrNotAssignee) {
		t.Fatalf("GetMine(outsider) error = %v, want ErrNotAssignee", err)
	}
	if _, err := topicService.SetOpen(context.Background(), createdTopic.ID, false); err != nil {
		t.Fatalf("close topic: %v", err)
	}
	if _, err := service.Upsert(context.Background(), UpsertInput{TopicID: createdTopic.ID, UserID: users[1].ID, Values: secondValues}); !errors.Is(err, ErrTopicClosed) {
		t.Fatalf("Upsert(closed) error = %v, want ErrTopicClosed", err)
	}
}

func newStagedFile(topicID, fieldID, userID uuid.UUID, objectKey, name string) model.File {
	return model.File{
		TopicID:      topicID,
		FieldID:      fieldID,
		UploadedByID: userID,
		ObjectKey:    objectKey,
		OriginalName: name,
		MimeType:     "application/pdf",
		SizeBytes:    10,
		Status:       model.FileStaged,
	}
}

func validIntegrationValues(fields []model.TopicField, fileID uuid.UUID, text, note string) map[string]json.RawMessage {
	values := map[string]json.RawMessage{
		fields[0].ID.String(): json.RawMessage(`"` + text + `"`),
		fields[1].ID.String(): json.RawMessage(`12.5`),
		fields[2].ID.String(): json.RawMessage(`"ม.2"`),
		fields[3].ID.String(): json.RawMessage(`["` + fileID.String() + `"]`),
	}
	if len(fields) > 4 && note != "" {
		values[fields[4].ID.String()] = json.RawMessage(`"` + note + `"`)
	}
	return values
}

func assertFileState(t *testing.T, db *gorm.DB, fileID uuid.UUID, status string, submissionID *uuid.UUID) {
	t.Helper()
	var file model.File
	if err := db.Where("uuid = ?", fileID).Take(&file).Error; err != nil {
		t.Fatalf("find file %s: %v", fileID, err)
	}
	if file.Status != status || file.SubmissionID == nil || submissionID == nil || *file.SubmissionID != *submissionID {
		t.Fatalf("file state = status %q submission %v, want %q/%v", file.Status, file.SubmissionID, status, submissionID)
	}
}

type recordingRemover struct {
	mu      sync.Mutex
	removed map[string]bool
}

func (r *recordingRemover) Trash(_ context.Context, objectKey string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.removed[objectKey] = true
	return nil
}

func (r *recordingRemover) wasRemoved(objectKey string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.removed[objectKey]
}
