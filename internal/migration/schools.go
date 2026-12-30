package migration

import (
	"fmt"

	"github.com/FhLk/SDMS-Backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ownedTables = []string{"accounts", "divisions", "academic_years", "topics", "audit_logs", "storage_deletions"}

// Schools upgrades the current schema without running historical data repairs.
func Schools(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if _, err := prepareSchools(tx); err != nil {
			return err
		}
		if err := finishSchools(tx); err != nil {
			return err
		}
		return revokePublicAccess(tx, "schools", "storage_deletions")
	})
}

// Add ownership before AutoMigrate attempts to create NOT NULL columns.
// All identifiers below are constants. Never backfill a partially populated
// school column on a later run, which could transfer records to main.
func prepareSchools(tx *gorm.DB) (main model.School, err error) {
	if err = tx.AutoMigrate(&model.School{}); err != nil {
		return
	}
	seed := model.School{Code: "main", Name: "โรงเรียนหลัก"}
	if err = tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "code"}}, DoNothing: true}).Create(&seed).Error; err != nil {
		return
	}
	if err = tx.Where("code = ?", "main").Take(&main).Error; err != nil {
		return
	}
	for _, table := range ownedTables {
		if !tx.Migrator().HasTable(table) || tx.Migrator().HasColumn(table, "school_id") {
			continue
		}
		if err = tx.Exec("ALTER TABLE " + table + " ADD COLUMN school_id uuid").Error; err != nil {
			return
		}
		if err = tx.Exec("UPDATE "+table+" SET school_id=? WHERE school_id IS NULL", main.ID).Error; err != nil {
			return
		}
		if err = tx.Exec("ALTER TABLE " + table + " ALTER COLUMN school_id SET NOT NULL").Error; err != nil {
			return
		}
	}
	return
}

func finishSchools(tx *gorm.DB) error {
	for _, table := range ownedTables {
		if err := tx.Exec("ALTER TABLE " + table + " ALTER COLUMN school_id SET NOT NULL").Error; err != nil {
			return err
		}
		if err := addSchoolFK(tx, table, "school", "school_id", "schools(id)", "RESTRICT"); err != nil {
			return err
		}
	}
	for _, sql := range []string{
		"CREATE UNIQUE INDEX IF NOT EXISTS uq_divisions_school_code ON divisions(school_id,code)",
		"CREATE UNIQUE INDEX IF NOT EXISTS uq_academic_years_school_year ON academic_years(school_id,year)",
		"CREATE UNIQUE INDEX IF NOT EXISTS uq_academic_years_school_current ON academic_years(school_id) WHERE is_current",
		"CREATE UNIQUE INDEX IF NOT EXISTS uq_storage_deletions_school_key ON storage_deletions(school_id,object_key)",
		"CREATE INDEX IF NOT EXISTS idx_accounts_school ON accounts(school_id)",
		"CREATE INDEX IF NOT EXISTS idx_topics_school_division_year ON topics(school_id,division_uuid,academic_year_uuid)",
		"CREATE INDEX IF NOT EXISTS idx_audit_school_cursor ON audit_logs(school_id,uuid)",
		"CREATE INDEX IF NOT EXISTS idx_storage_school_retry ON storage_deletions(school_id,next_retry_at)",
		"DROP INDEX IF EXISTS idx_divisions_code,idx_academic_years_year,uq_academic_years_current,idx_storage_deletions_object_key",
	} {
		if err := tx.Exec(sql).Error; err != nil {
			return err
		}
	}
	for _, table := range []string{"accounts", "academic_years", "divisions"} {
		if err := tx.Exec("CREATE UNIQUE INDEX IF NOT EXISTS uq_" + table + "_school_uuid ON " + table + "(school_id,uuid)").Error; err != nil {
			return err
		}
	}
	for _, ref := range []struct{ table, column, parent string }{
		{"topics", "division_uuid", "divisions"},
		{"topics", "academic_year_uuid", "academic_years"},
		{"topics", "created_by_uuid", "accounts"},
		{"divisions", "head_user_uuid", "accounts"},
	} {
		action := "RESTRICT"
		if ref.column == "head_user_uuid" {
			action = "SET NULL (head_user_uuid)"
		}
		if err := addSchoolFK(tx, ref.table, "school_"+ref.column, "school_id,"+ref.column, ref.parent+"(school_id,uuid)", action); err != nil {
			return err
		}
	}
	return nil
}

func addSchoolFK(tx *gorm.DB, table, suffix, cols, target, action string) error {
	name := "fk_" + table + "_" + suffix
	if tx.Migrator().HasConstraint(table, name) {
		return nil
	}
	return tx.Exec(fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s FOREIGN KEY (%s) REFERENCES %s ON DELETE %s", table, name, cols, target, action)).Error
}
