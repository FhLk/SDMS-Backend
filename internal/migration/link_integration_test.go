package migration_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/migration"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/testutil"
	"github.com/FhLk/SDMS-Backend/internal/topic"
	"github.com/google/uuid"
)

func TestTopicFieldTypesMigrationPostgreSQL(t *testing.T) {
	db := testutil.PostgreSQL(t)
	user := model.User{Username: "existing-teacher", FirstName: "Existing", PasswordHash: "hash"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	var division model.Division
	if err := db.First(&division).Error; err != nil {
		t.Fatal(err)
	}
	assignees := []uuid.UUID{user.ID}
	work, err := topic.NewService(db).Create(context.Background(), topic.CreateInput{
		DivisionID: division.ID, CreatedByID: user.ID, Title: "Existing work", DueDate: "2099-12-31",
		AssigneeIDs: &assignees, Fields: []topic.FieldInput{
			{Position: 1, Type: model.FieldChoice, Label: "Existing field", Required: true, Options: []string{"A", "B"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	key := work.Fields[0].ID.String()
	answer := model.Submission{
		TopicID: work.ID, UserID: user.ID, SubmittedAt: time.Now(),
		Values: []byte(`{"` + key + `":"B"}`),
	}
	if err := db.Create(&answer).Error; err != nil {
		t.Fatal(err)
	}
	// Upgrade a pre-link database with the targeted command.
	if err := db.Exec(`ALTER TABLE topic_fields DROP CONSTRAINT chk_topic_fields_type,
		ALTER COLUMN type TYPE varchar(10),
		ADD CONSTRAINT chk_topic_fields_type CHECK (type IN ('text','para','num','date','choice','file'))`).Error; err != nil {
		t.Fatal(err)
	}
	if err := migration.TopicFieldTypes(db); err != nil {
		t.Fatal(err)
	}
	var existing model.TopicField
	if err := db.First(&existing, "uuid=?", work.Fields[0].ID).Error; err != nil || existing.Type != model.FieldChoice || existing.Label != "Existing field" {
		t.Fatalf("existing field changed: %+v, %v", existing, err)
	}
	link := model.TopicField{TopicID: work.ID, Position: 2, Type: model.FieldLink, Label: "New link"}
	if err := db.Create(&link).Error; err != nil {
		t.Fatalf("upgraded database rejects link: %v", err)
	}
	// The full migration must also handle the last release with link support.
	if err := db.Exec(`ALTER TABLE topic_fields DROP CONSTRAINT chk_topic_fields_type,
		ALTER COLUMN type TYPE varchar(10),
		ADD CONSTRAINT chk_topic_fields_type CHECK (type IN ('text','para','num','date','choice','file','link'))`).Error; err != nil {
		t.Fatal(err)
	}
	if err := migration.Up(db, time.Now()); err != nil {
		t.Fatal(err)
	}
	multi := model.TopicField{TopicID: work.ID, Position: 3, Type: model.FieldMultiChoice, Label: "Levels", Options: []byte(`["A","B"]`)}
	if err := db.Create(&multi).Error; err != nil {
		t.Fatalf("upgraded database rejects multichoice: %v", err)
	}
	if err := migration.TopicFieldTypes(db); err != nil {
		t.Fatalf("repeat migration with multichoice data: %v", err)
	}
	var stored model.Submission
	if err := db.First(&stored, "uuid=?", answer.ID).Error; err != nil {
		t.Fatal(err)
	}
	var values map[string]string
	if err := json.Unmarshal(stored.Values, &values); err != nil || values[key] != "B" {
		t.Fatalf("existing single choice changed: %s, %v", stored.Values, err)
	}
	if err := db.Model(&link).Update("type", "unknown").Error; err == nil {
		t.Fatal("upgraded check accepted an unsupported type")
	}
	var count int64
	if err := db.Model(&model.TopicAssignee{}).Where("topic_uuid=?", work.ID).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("existing assignments changed: %d, %v", count, err)
	}
}
