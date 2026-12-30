package storagecleanup

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/testutil"
	"gorm.io/gorm"
)

type removeFunc func(context.Context, string) error

func (f removeFunc) Trash(ctx context.Context, key string) error { return f(ctx, key) }

func TestRetryAfterPartialStorageFailure(t *testing.T) {
	db := testutil.PostgreSQL(t)
	ctx := testutil.MainContext()
	calls := map[string]int{}
	store := removeFunc(func(_ context.Context, key string) error {
		calls[key]++
		if key == "second" && calls[key] == 1 {
			return errors.New("storage offline")
		}
		return nil
	})
	err := Transaction(ctx, db, store, "", func(_ *gorm.DB, enqueue Enqueue) error {
		for _, key := range []string{"first", "second", "second", "third"} {
			if err := enqueue(key); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("storage failure changed committed result: %v", err)
	}
	var job model.StorageDeletion
	if err := db.Where("object_key = ?", "second").Take(&job).Error; err != nil || job.Attempts != 1 || !job.NextRetryAt.After(job.CreatedAt) {
		t.Fatalf("missing retry: %+v, %v", job, err)
	}
	// A fresh worker can finish other jobs while the failed one is leased.
	if n, err := Drain(ctx, db, store, 10); err != nil || n != 1 || calls["second"] != 1 {
		t.Fatalf("unexpected early retry: %v, %d, %v", calls, n, err)
	}
	if err := db.Model(&job).Update("next_retry_at", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	if n, err := Drain(ctx, db, store, 10); err != nil || n != 1 || calls["first"] != 1 || calls["second"] != 2 || calls["third"] != 1 {
		t.Fatalf("unexpected retry: %v, %d, %v", calls, n, err)
	}
	var left int64
	if err := db.Model(&model.StorageDeletion{}).Count(&left).Error; err != nil || left != 0 {
		t.Fatalf("pending after retry: %d, %v", left, err)
	}
}

func TestConcurrentCleanupAfterRestart(t *testing.T) {
	db := testutil.PostgreSQL(t)
	ctx := testutil.MainContext()
	// Simulate a crash between commit and the first storage request.
	if err := Transaction(ctx, db, nil, "", func(_ *gorm.DB, enqueue Enqueue) error {
		return enqueue("committed")
	}); err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := Drain(ctx, db, removeFunc(func(ctx context.Context, _ string) error {
			close(started)
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}), 1)
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("worker did not claim the job: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("worker timed out")
	}
	// NOWAIT proves storage I/O does not hold a row lock.
	if err := db.Exec("SELECT uuid FROM storage_deletions FOR UPDATE NOWAIT").Error; err != nil {
		t.Errorf("deletion is holding a database lock: %v", err)
	}
	duplicate := removeFunc(func(context.Context, string) error { return errors.New("duplicate delete") })
	if n, err := Drain(ctx, db, duplicate, 1); err != nil || n != 0 {
		t.Errorf("second worker reclaimed an active job: %d, %v", n, err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestRollbackAndLiveAvatarProtection(t *testing.T) {
	db := testutil.PostgreSQL(t)
	ctx := testutil.MainContext()
	account := model.User{Username: "owner", PasswordHash: "test", FirstName: "Owner", AvatarKey: "live"}
	if err := db.Create(&account).Error; err != nil {
		t.Fatal(err)
	}
	var removed []string
	store := removeFunc(func(_ context.Context, key string) error {
		removed = append(removed, key)
		return nil
	})
	rejected := errors.New("reject upload")
	err := Transaction(ctx, db, store, "rejected", func(_ *gorm.DB, enqueue Enqueue) error {
		if err := enqueue("live"); err != nil {
			return err
		}
		return rejected
	})
	if !errors.Is(err, rejected) || len(removed) != 1 || removed[0] != "rejected" {
		t.Fatalf("wrong object removed on rollback: %v, %v", removed, err)
	}
	if err := db.Create(&model.StorageDeletion{ObjectKey: "live"}).Error; err != nil {
		t.Fatal(err)
	}
	if n, err := Drain(ctx, db, store, 1); n != 0 || err == nil || len(removed) != 1 {
		t.Fatalf("worker did not protect live avatar: %v, %v", removed, err)
	}
}
