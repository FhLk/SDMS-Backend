package migration

import (
	"fmt"

	"github.com/FhLk/SDMS-Backend/internal/model"
	"gorm.io/gorm"
)

// TopicFieldTypes removes the old varchar(10) limit and refreshes the named
// check from the model. AutoMigrate alone does not replace an existing check.
func TopicFieldTypes(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL lock_timeout = '5s'").Error; err != nil {
			return fmt.Errorf("set field type migration lock timeout: %w", err)
		}
		if err := tx.Exec(`ALTER TABLE topic_fields
			DROP CONSTRAINT IF EXISTS chk_topic_fields_type,
			ALTER COLUMN type TYPE text`).Error; err != nil {
			return fmt.Errorf("prepare topic field types: %w", err)
		}
		if err := tx.Migrator().CreateConstraint(&model.TopicField{}, "chk_topic_fields_type"); err != nil {
			return fmt.Errorf("check topic field types: %w", err)
		}
		return nil
	})
}
