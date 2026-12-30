package auth

import (
	"errors"
	"testing"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/testutil"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

func TestLoginWindowSlides(t *testing.T) {
	start := time.Unix(1000, 0)
	var state model.LoginLimit
	for _, minute := range []int{0, 3, 8, 13, 15} {
		if recordFailure(&state, start.Add(time.Duration(minute)*time.Minute)) {
			t.Fatal("counted a failure outside the window")
		}
	}
	if !recordFailure(&state, start.Add(16*time.Minute)) || !state.ExpiresAt.Equal(start.Add(31*time.Minute)) {
		t.Fatalf("cooldown should start at the fifth recent failure: %+v", state)
	}
}

func TestLoginLimitsPostgreSQL(t *testing.T) {
	db := testutil.PostgreSQL(t)
	ctx := t.Context()
	hash, err := bcrypt.GenerateFromPassword([]byte("right-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"teacher", "second"} {
		if err := db.Create(&model.User{Username: name, PasswordHash: string(hash), FirstName: name}).Error; err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().Truncate(time.Second)
	newService := func() *Service {
		s, err := New(db, time.Hour, testJWTSecret)
		if err != nil {
			t.Fatal(err)
		}
		s.now = func() time.Time { return now }
		return s
	}
	s := newService()
	check := func(name, password string, wantWait time.Duration) {
		t.Helper()
		r, err := s.Login(ctx, LoginInput{Username: name, Password: password})
		var limited *LoginLimited
		switch {
		case wantWait > 0:
			if !errors.As(err, &limited) || limited.RetryAfter != wantWait || r.Token != "" {
				t.Fatalf("expected cooldown %s, got %v %v", wantWait, limited, err)
			}
		case password == "right-password":
			if err != nil || r.Token == "" {
				t.Fatalf("expected successful login: %v", err)
			}
		default:
			if !errors.Is(err, ErrInvalidCredentials) {
				t.Fatalf("expected invalid credentials: %v", err)
			}
		}
	}
	for range 4 {
		check("teacher", "wrong", 0)
	}
	check(" teacher ", "right-password", 0)
	for range 4 {
		check("  TeaCHer  ", "wrong", 0)
		check("missing", "wrong", 0)
	}
	now = now.Add(time.Minute)
	check("teacher", "wrong", 15*time.Minute)
	check("missing", "wrong", 15*time.Minute)
	s = newService()
	now = now.Add(14 * time.Minute)
	check("teacher", "right-password", time.Minute)
	check("missing", "wrong", time.Minute)
	check("second", "right-password", 0)
	var count int64
	if err := db.Model(&model.Session{}).Count(&count).Error; err != nil || count != 2 {
		t.Fatalf("expected only 2 successful sessions: %d %v", count, err)
	}
	now = now.Add(time.Minute)
	check("teacher", "right-password", 0)
	check("missing", "wrong", 0)
	now = now.Add(15 * time.Minute)
	if err := s.CleanupLoginLimits(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.LoginLimit{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("stale state: %d %v", count, err)
	}

	// Hold the same transaction lock as another instance during bcrypt.
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", hashToken("login:teacher")).Error; err != nil {
			return err
		}
		check("TEACHER", "right-password", time.Second)
		check("second", "right-password", 0)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
