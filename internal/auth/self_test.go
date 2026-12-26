package auth

import (
	"context"
	"errors"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/testutil"
	"golang.org/x/crypto/bcrypt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSelfAccountTransactionsWithPostgreSQL(t *testing.T) {
	db := testutil.PostgreSQL(t)
	ctx := context.Background()
	hash, _ := bcrypt.GenerateFromPassword([]byte("old-password"), bcrypt.DefaultCost)
	user := model.User{Username: "teacher", FirstName: "ชื่อเดิม", PasswordHash: string(hash)}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	s, err := New(db, time.Hour, testJWTSecret)
	if err != nil {
		t.Fatal(err)
	}
	login := func() string {
		t.Helper()
		l, err := s.Login(ctx, LoginInput{Username: user.Username, Password: "old-password"})
		if err != nil {
			t.Fatal(err)
		}
		return l.Token
	}
	one, two := login(), login()
	name := "  ชื่อใหม่  "
	p, err := s.UpdateProfile(ctx, one, UpdateProfileInput{FirstName: &name})
	if err != nil || p.User.FirstName != "ชื่อใหม่" || p.User.IsAdmin || p.User.IsExec {
		t.Fatalf("profile: %+v %v", p, err)
	}
	blank := " "
	if _, err := s.UpdateProfile(ctx, one, UpdateProfileInput{FirstName: &blank}); err == nil {
		t.Fatal("blank name accepted")
	}
	if err := s.ChangePassword(ctx, one, ChangePasswordInput{CurrentPassword: "wrong-password", NewPassword: "new-password"}); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("wrong password: %v", err)
	}
	if _, err := s.CurrentUser(ctx, two); err != nil {
		t.Fatal("failed password change revoked sessions")
	}
	// Audit failure must roll back the password and session revocation together.
	if err := db.Exec("ALTER TABLE audit_logs ADD CONSTRAINT reject_self_change CHECK (action <> 'user.password_changed') NOT VALID").Error; err != nil {
		t.Fatal(err)
	}
	if err := s.ChangePassword(ctx, one, ChangePasswordInput{CurrentPassword: "old-password", NewPassword: "new-password"}); err == nil {
		t.Fatal("audit failure accepted")
	}
	if _, err := s.CurrentUser(ctx, one); err != nil {
		t.Fatal("failed transaction revoked session")
	}
	if err := db.Exec("ALTER TABLE audit_logs DROP CONSTRAINT reject_self_change").Error; err != nil {
		t.Fatal(err)
	}
	// Concurrent changes cannot both validate the same old password/session.
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, token := range []string{one, two} {
		wg.Add(1)
		go func(token string) {
			defer wg.Done()
			results <- s.ChangePassword(ctx, token, ChangePasswordInput{CurrentPassword: "old-password", NewPassword: "new-password"})
		}(token)
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		} else if !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("unexpected concurrent error: %v", err)
		}
	}
	if success != 1 {
		t.Fatalf("successful password changes=%d", success)
	}
	for _, token := range []string{one, two} {
		if _, err := s.CurrentUser(ctx, token); !errors.Is(err, ErrUnauthenticated) {
			t.Fatal("old session survived")
		}
	}
	if _, err := s.Login(ctx, LoginInput{Username: user.Username, Password: "old-password"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal("old password survived")
	}
	if _, err := s.Login(ctx, LoginInput{Username: user.Username, Password: "new-password"}); err != nil {
		t.Fatal(err)
	}
	var events []model.AuditLog
	if err := db.Find(&events).Error; err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if strings.Contains(string(event.Metadata), "password") || strings.Contains(string(event.Metadata), "ชื่อใหม่") {
			t.Fatal("sensitive audit data")
		}
	}
}
