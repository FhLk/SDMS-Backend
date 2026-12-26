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
		return revokePublicAccess(tx, "submission_drafts", "draft_files", "notifications")
	})
}
