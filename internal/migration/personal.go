package migration

import (
	"fmt"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"gorm.io/gorm"
)

// PersonalWorkspace adds only these feature tables to an existing installation.
// It deliberately avoids legacy account/assignment repairs in the full Up.
func PersonalWorkspace(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		for _, value := range []any{&model.SubmissionDraft{}, &model.DraftFile{}, &model.Notification{}} {
			if !tx.Migrator().HasTable(value) {
				if err := tx.Migrator().CreateTable(value); err != nil {
					return fmt.Errorf("create personal workspace table: %w", err)
				}
			}
		}
		// These are private application tables, not a Supabase Data API surface.
		if err := tx.Exec("REVOKE ALL ON TABLE submission_drafts, draft_files, notifications FROM PUBLIC").Error; err != nil {
			return err
		}
		var roles []string
		if err := tx.Raw("SELECT rolname FROM pg_roles WHERE rolname IN ('anon','authenticated')").Scan(&roles).Error; err != nil {
			return err
		}
		for _, role := range roles { // Only the two fixed role names above can appear.
			if err := tx.Exec("REVOKE ALL ON TABLE submission_drafts, draft_files, notifications FROM \"" + role + "\"").Error; err != nil {
				return err
			}
		}
		return nil
	})
}
