// Package storagecleanup deletes immutable, uniquely named objects after the
// transaction removing their last reference has committed.
package storagecleanup

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/tenant"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Remover interface {
	Trash(context.Context, string) error
}

type Enqueue func(key string) error

const deleteTimeout = 10 * time.Second

// Transaction records deletions together with the metadata change. freshKey,
// if present, belongs to a new upload that must be discarded on rejection.
func Transaction(ctx context.Context, db *gorm.DB, store Remover, freshKey string, change func(*gorm.DB, Enqueue) error) error {
	schoolID := tenant.ID(ctx)
	if schoolID == uuid.Nil {
		return tenant.ErrMissing
	}
	var ids []uuid.UUID
	add := func(tx *gorm.DB, key string) error {
		if checker, ok := store.(interface{ CheckStorage(context.Context) error }); ok {
			if err := checker.CheckStorage(ctx); err != nil {
				return err
			}
		}
		job := model.StorageDeletion{SchoolID: schoolID, ObjectKey: key}
		result := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "school_id"}, {Name: "object_key"}}, DoNothing: true}).Create(&job)
		if result.Error != nil {
			return fmt.Errorf("queue storage deletion: %w", result.Error)
		}
		if result.RowsAffected == 1 {
			ids = append(ids, job.ID)
		}
		return nil
	}
	var readyToCommit bool
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := change(tx, func(key string) error { return add(tx, key) }); err != nil {
			return err
		}
		readyToCommit = true
		return nil
	})
	if err != nil {
		// A lost COMMIT response is ambiguous. Never delete a new object that
		// may now be referenced by a committed row.
		if freshKey == "" || readyToCommit {
			return err
		}
		ids = nil
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), deleteTimeout)
		defer cancel()
		if enqueueErr := add(db.WithContext(cleanup), freshKey); enqueueErr != nil {
			return errors.Join(err, enqueueErr)
		}
	}
	// A GORM savepoint can succeed while its outer transaction still rolls
	// back. Only the independent worker may drain those jobs after commit.
	if _, nested := db.Statement.ConnPool.(gorm.TxCommitter); nested || len(ids) == 0 || store == nil {
		return err
	}
	// Best effort only. Bound the total delay even for a large submission.
	cleanup, cancel := context.WithTimeout(ctx, deleteTimeout)
	defer cancel()
	for _, id := range ids {
		if cleanup.Err() != nil {
			break
		}
		if _, runErr := processOne(cleanup, db, store, id); runErr != nil {
			log.Printf("storage deletion %s deferred: %v", id, runErr)
			break
		}
	}
	return err
}

// Drain retries committed jobs, including jobs left by a stopped process.
func Drain(ctx context.Context, db *gorm.DB, store Remover, limit int) (int, error) {
	if store == nil {
		return 0, errors.New("storage cleanup requires an object store")
	}
	if _, nested := db.Statement.ConnPool.(gorm.TxCommitter); nested {
		return 0, errors.New("storage cleanup requires a connection outside a transaction")
	}
	var cleaned int
	var failures []error
	for range limit {
		found, err := processOne(ctx, db, store, uuid.Nil)
		if err != nil {
			failures = append(failures, err)
		} else if found {
			cleaned++
		}
		if !found || ctx.Err() != nil {
			break
		}
	}
	return cleaned, errors.Join(failures...)
}

func processOne(ctx context.Context, db *gorm.DB, store Remover, id uuid.UUID) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, deleteTimeout)
	defer cancel()
	db = tenant.DB(db, ctx)
	// The single UPDATE commits the lease before any storage I/O. If a
	// worker crashes, the same job becomes eligible again after one minute.
	candidate := tenant.Direct(db).Model(&model.StorageDeletion{}).Select("uuid").
		Where("next_retry_at <= CURRENT_TIMESTAMP").
		Order("next_retry_at, uuid").Limit(1).
		Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"})
	if id != uuid.Nil {
		candidate = candidate.Where("uuid = ?", id)
	}
	var job struct {
		model.StorageDeletion
		InUse bool
	}
	result := db.Raw(`UPDATE storage_deletions
		SET attempts = attempts + 1, next_retry_at = CURRENT_TIMESTAMP + interval '1 minute'
		WHERE school_id=? AND uuid = (?) RETURNING uuid, school_id, object_key, attempts,
			EXISTS (SELECT 1 FROM files JOIN topics ON topics.uuid=files.topic_uuid WHERE topics.school_id=storage_deletions.school_id AND files.status <> 'trashed' AND object_key = storage_deletions.object_key)
			OR EXISTS (SELECT 1 FROM accounts WHERE school_id=storage_deletions.school_id AND avatar_key <> '' AND avatar_key = storage_deletions.object_key)
			AS in_use`, tenant.ID(ctx), candidate).Scan(&job)
	if result.Error != nil {
		return false, fmt.Errorf("claim storage deletion: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return false, nil
	}
	if job.InUse {
		return true, fmt.Errorf("storage deletion %s still has a live reference", job.ID)
	}
	if err := store.Trash(tenant.WithSchool(ctx, job.SchoolID), job.ObjectKey); err != nil {
		return true, fmt.Errorf("delete object for job %s (attempt %d): %w", job.ID, job.Attempts, err)
	}
	// A crash between Trash and this acknowledgement is safe: both stores
	// treat deleting an already absent key as success.
	if err := tenant.Direct(db).Where("uuid = ? AND attempts = ?", job.ID, job.Attempts).Delete(&model.StorageDeletion{}).Error; err != nil {
		return true, fmt.Errorf("acknowledge storage deletion: %w", err)
	}
	return true, nil
}
