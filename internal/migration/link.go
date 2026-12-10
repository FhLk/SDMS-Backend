package migration

import (
	"fmt"

	"gorm.io/gorm"
)

// LinkFields upgrades the existing named check, which AutoMigrate does not
// replace when its definition changes. No answers or existing fields change.
func LinkFields(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL lock_timeout = '5s'").Error; err != nil {
			return fmt.Errorf("set link field migration lock timeout: %w", err)
		}
		if err := tx.Exec(`ALTER TABLE topic_fields
			DROP CONSTRAINT IF EXISTS chk_topic_fields_type,
			ADD CONSTRAINT chk_topic_fields_type
			CHECK (type IN ('text','para','num','date','choice','file','link'))`).Error; err != nil {
			return fmt.Errorf("enable link fields: %w", err)
		}
		return nil
	})
}
