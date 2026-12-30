package migration_test

import (
	"testing"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/migration"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/testutil"
	"github.com/google/uuid"
)

// Simulate the former single-school release inside a disposable schema.
func TestUpgradeSingleSchool(t *testing.T) {
	db := testutil.PostgreSQL(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	u := model.User{Username: "original", FirstName: "Original", PasswordHash: "original-hash", AvatarKey: "sdms/avatars/a.png"}
	must(db.Create(&u).Error)
	var d model.Division
	var y model.AcademicYear
	must(db.First(&d).Error)
	must(db.First(&y).Error)
	work := model.Topic{DivisionID: d.ID, AcademicYearID: y.ID, CreatedByID: u.ID, Semester: 1, DueDate: time.Now(), Title: "original"}
	must(db.Create(&work).Error)
	must(db.Create(&model.AuditLog{ActorName: "system", Action: "create", Resource: "topic"}).Error)
	must(db.Create(&model.StorageDeletion{ObjectKey: "sdms/test"}).Error)

	tables := []string{"topics", "divisions", "academic_years", "audit_logs", "storage_deletions", "accounts"}
	for _, table := range tables {
		must(db.Exec("ALTER TABLE " + table + " DROP COLUMN school_id CASCADE").Error)
	}
	must(db.Exec("DROP TABLE schools").Error)
	for _, statement := range []string{
		"CREATE UNIQUE INDEX idx_divisions_code ON divisions(code)",
		"CREATE UNIQUE INDEX idx_academic_years_year ON academic_years(year)",
		"CREATE UNIQUE INDEX uq_academic_years_current ON academic_years(is_current) WHERE is_current",
		"CREATE UNIQUE INDEX idx_storage_deletions_object_key ON storage_deletions(object_key)",
	} {
		must(db.Exec(statement).Error)
	}
	must(migration.Schools(db))
	var main model.School
	must(db.Where("code='main'").Take(&main).Error)
	for _, table := range tables {
		var count int64
		must(db.Table(table).Where("school_id=?", main.ID).Count(&count).Error)
		want := int64(1)
		if table == "divisions" {
			want = 4
		}
		if count != want {
			t.Fatalf("%s has %d migrated rows", table, count)
		}
	}
	var old model.User
	must(db.Where("uuid=?", u.ID).Take(&old).Error)
	if old.PasswordHash != u.PasswordHash || old.AvatarKey != u.AvatarKey {
		t.Fatal("legacy fields changed")
	}
	second := model.School{Code: "two", Name: "Second"}
	must(db.Create(&second).Error)
	must(migration.SeedSchool(db, second.ID, time.Now()))
	must(db.Create(&model.StorageDeletion{SchoolID: second.ID, ObjectKey: "sdms/test"}).Error)
	must(migration.Schools(db))
	must(migration.Up(db, time.Now()))
	var other model.Division
	must(db.Where("school_id=? AND code=?", second.ID, d.Code).Take(&other).Error)
	if err := db.Model(&work).Update("division_uuid", other.ID).Error; err == nil {
		t.Fatal("accepted cross-school topic")
	}
	if err := db.Model(&other).Update("head_user_uuid", u.ID).Error; err == nil {
		t.Fatal("accepted cross-school head")
	}
	for _, row := range []any{
		&model.AcademicYear{SchoolID: second.ID, Year: y.Year},
		&model.AcademicYear{SchoolID: second.ID, Year: y.Year + 1, IsCurrent: true},
		&model.Division{SchoolID: second.ID, Code: d.Code, Name: "Duplicate"},
		&model.User{SchoolID: second.ID, Username: u.Username, FirstName: "Duplicate", PasswordHash: "fake"},
		&model.School{Code: "main", Name: "Duplicate"},
		&model.StorageDeletion{SchoolID: uuid.New(), ObjectKey: "orphan"},
	} {
		if err := db.Create(row).Error; err == nil {
			t.Fatalf("accepted invalid %T", row)
		}
	}
}
