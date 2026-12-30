// Package tenant carries verified school ownership through application calls.
package tenant

import (
	"context"
	"errors"

	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type schoolKey struct{}
type recordKey struct{}

// WithRecord retains the school loaded during authentication. This avoids
// borrowing a second database connection while a file row is locked.
func WithRecord(ctx context.Context, s model.School) context.Context {
	return context.WithValue(WithSchool(ctx, s.ID), recordKey{}, s)
}

func Record(ctx context.Context) (model.School, bool) {
	s, ok := ctx.Value(recordKey{}).(model.School)
	return s, ok && s.ID == ID(ctx)
}

// ErrMissing prevents database work without an authenticated school.
var ErrMissing = errors.New("verified school required")

// WithSchool is used only after session verification or by trusted local jobs.
func WithSchool(ctx context.Context, id uuid.UUID) context.Context {
	return context.WithValue(ctx, schoolKey{}, id)
}

func ID(ctx context.Context) uuid.UUID {
	id, _ := ctx.Value(schoolKey{}).(uuid.UUID)
	return id
}

func DB(db *gorm.DB, ctx context.Context) *gorm.DB {
	q := db.WithContext(ctx)
	if ID(ctx) == uuid.Nil {
		q.AddError(ErrMissing)
	}
	return q
}

func School(db *gorm.DB) uuid.UUID { return ID(db.Statement.Context) }

// Direct uses the current table (or alias) so joins never resolve an ambiguous school_id.
func Direct(db *gorm.DB) *gorm.DB {
	return db.Where(clause.Eq{Column: clause.Column{Table: clause.CurrentTable, Name: "school_id"}, Value: School(db)})
}

// TopicChild scopes records owned via their topic, including GORM preloads.
func TopicChild(db *gorm.DB) *gorm.DB {
	return db.Where("topic_uuid IN (SELECT uuid FROM topics WHERE school_id = ?)", School(db))
}

func DraftFile(db *gorm.DB) *gorm.DB {
	return db.Where("draft_uuid IN (SELECT d.uuid FROM submission_drafts d JOIN topics t ON t.uuid=d.topic_uuid WHERE t.school_id=?)", School(db))
}

func Session(db *gorm.DB) *gorm.DB {
	return db.Where("user_uuid IN (SELECT uuid FROM accounts WHERE school_id=?)", School(db))
}
