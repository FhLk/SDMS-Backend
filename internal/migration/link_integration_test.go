package migration_test

import (
	"context"
	"testing"

	"github.com/FhLk/SDMS-Backend/internal/migration"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/testutil"
	"github.com/FhLk/SDMS-Backend/internal/topic"
	"github.com/google/uuid"
)

func TestLinkFieldsMigrationUpgradesExistingConstraintPostgreSQL(t *testing.T) {
	db := testutil.PostgreSQL(t)
	user := model.User{Username: "existing-teacher", FirstName: "Existing", PasswordHash: "hash"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	var division model.Division
	if err := db.First(&division).Error; err != nil {
		t.Fatal(err)
	}
	assignees := []uuid.UUID{user.UUID}
	work, err := topic.NewService(db).Create(context.Background(), topic.CreateInput{
		DivisionUUID: division.UUID, CreatedByUUID: user.UUID, Title: "Existing work", DueDate: "2099-12-31",
		AssigneeUUIDs: &assignees, Fields: []topic.FieldInput{{Position: 1, Type: model.FieldText, Label: "Existing field", Required: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Recreate the check from the previous release to exercise the upgrade path.
	if err := db.Exec(`ALTER TABLE topic_fields DROP CONSTRAINT chk_topic_fields_type,
		ADD CONSTRAINT chk_topic_fields_type CHECK (type IN ('text','para','num','date','choice','file'))`).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := migration.LinkFields(db); err != nil {
			t.Fatal(err)
		}
	}
	var existing model.TopicField
	if err := db.First(&existing, "uuid=?", work.Fields[0].UUID).Error; err != nil || existing.Type != model.FieldText || existing.Label != "Existing field" {
		t.Fatalf("existing field changed: %+v, %v", existing, err)
	}
	link := model.TopicField{TopicUUID: work.UUID, Position: 2, Type: model.FieldLink, Label: "New link"}
	if err := db.Create(&link).Error; err != nil {
		t.Fatalf("upgraded database rejects link: %v", err)
	}
	if err := db.Model(&link).Update("type", "unsupported").Error; err == nil {
		t.Fatal("upgraded check accepted an unsupported type")
	}
	var count int64
	if err := db.Model(&model.TopicAssignee{}).Where("topic_uuid=?", work.UUID).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("existing assignments changed: %d, %v", count, err)
	}
}
