package migration_test

import (
	"testing"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/migration"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/testutil"
)

func TestPersonalOnlyMigrationPreservesExistingData(t *testing.T) {
	db := testutil.PostgreSQL(t)
	// Simulate an existing installation before these three tables were added.
	if err := db.Migrator().DropTable(&model.DraftFile{}, &model.SubmissionDraft{}, &model.Notification{}); err != nil {
		t.Fatal(err)
	}
	user := model.User{Username: "existing-admin", FirstName: "Existing", PasswordHash: "hash", IsAdmin: true}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	var division model.Division
	var year model.AcademicYear
	if err := db.First(&division).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Where("is_current").Take(&year).Error; err != nil {
		t.Fatal(err)
	}
	work := model.Topic{DivisionUUID: division.UUID, AcademicYearUUID: year.UUID, Semester: 1, Title: "Existing", DueDate: time.Now(), CreatedByUUID: user.UUID}
	if err := db.Create(&work).Error; err != nil {
		t.Fatal(err)
	}
	assigned := model.TopicAssignee{TopicUUID: work.UUID, UserUUID: user.UUID}
	if err := db.Create(&assigned).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := migration.PersonalWorkspace(db); err != nil {
			t.Fatal(err)
		}
	}
	var count int64
	if err := db.Model(&model.TopicAssignee{}).Where("uuid=?", assigned.UUID).Count(&count).Error; err != nil || count != 1 {
		t.Fatal("personal-only migration changed existing assignments")
	}
	for _, table := range []string{"submission_drafts", "draft_files", "notifications"} {
		if !db.Migrator().HasTable(table) {
			t.Fatalf("missing %s", table)
		}
	}
	if err := db.Raw(`SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace CROSS JOIN LATERAL aclexplode(c.relacl) a WHERE n.nspname=current_schema() AND c.relname IN ('submission_drafts','draft_files','notifications') AND a.grantee=0`).Scan(&count).Error; err != nil || count != 0 {
		t.Fatalf("private table PUBLIC grants: %d %v", count, err)
	}
}
