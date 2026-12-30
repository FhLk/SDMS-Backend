// Package auth จัดการ login, JWT session และข้อมูลผู้ใช้ปัจจุบัน.
package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/tenant"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	// ErrInvalidCredentials intentionally covers missing users, wrong passwords,
	// and deactivated users so callers cannot enumerate account state.
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrUnauthenticated    = errors.New("authentication required")
	dummyPasswordHash     = mustDummyPasswordHash()
)

// LoginInput contains credentials and audit metadata for a new session.
type LoginInput struct {
	Username  string
	Password  string
	IP        string
	UserAgent string
}

// LoginResult supplies the signed JWT to the cookie handler.
type LoginResult struct {
	Token     string
	ExpiresAt time.Time
}

// Profile contains the user and organization data returned by GET /api/me.
type Profile struct {
	School        model.School
	User          model.User
	Divisions     []model.Division
	HeadDivisions []model.Division
}

// Service owns authentication rules and persistent session operations.
type Service struct {
	db         *gorm.DB
	sessionTTL time.Duration
	now        func() time.Time
	signingKey []byte
}

// New creates an authentication service backed by PostgreSQL through GORM.
func New(db *gorm.DB, sessionTTL time.Duration, secret string) (*Service, error) {
	if len(strings.TrimSpace(secret)) < 32 {
		return nil, errors.New("JWT_SECRET must contain at least 32 bytes")
	}
	if sessionTTL < time.Second || sessionTTL%time.Second != 0 {
		return nil, errors.New("SESSION_TTL must be a positive whole number of seconds")
	}
	return &Service{
		db:         db,
		sessionTTL: sessionTTL,
		now:        time.Now,
		signingKey: []byte(secret),
	}, nil
}

// Login verifies bcrypt credentials and creates a new server-side session.
func (s *Service) Login(ctx context.Context, input LoginInput) (LoginResult, error) {
	username := strings.ToLower(strings.TrimSpace(input.Username))

	var user model.User
	query := s.db.WithContext(ctx).Where("username = ?", username).Limit(1).Find(&user)
	if query.Error != nil {
		return LoginResult{}, fmt.Errorf("find login user: %w", query.Error)
	}
	if query.RowsAffected == 0 {
		// Run bcrypt even when the user is absent to reduce username timing leaks.
		_ = bcrypt.CompareHashAndPassword(dummyPasswordHash, []byte(input.Password))
		return LoginResult{}, ErrInvalidCredentials
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(input.Password)); err != nil {
		return LoginResult{}, ErrInvalidCredentials
	}
	if user.DeactivatedAt != nil {
		return LoginResult{}, ErrInvalidCredentials
	}

	sessionID, err := uuid.NewV7()
	if err != nil {
		return LoginResult{}, fmt.Errorf("generate session ID: %w", err)
	}
	now := s.now().UTC().Truncate(time.Second)
	expiresAt := now.Add(s.sessionTTL)
	token, err := s.signSession(user.ID, sessionID, user.SchoolID, now, expiresAt)
	if err != nil {
		return LoginResult{}, fmt.Errorf("sign session JWT: %w", err)
	}
	session := model.Session{
		IDModel:    model.IDModel{ID: sessionID},
		TokenHash:  hashToken(token),
		UserID:     user.ID,
		ExpiresAt:  expiresAt,
		LastSeenAt: now,
		IP:         truncate(input.IP, 45),
		UserAgent:  truncate(input.UserAgent, 300),
		CreatedAt:  now,
	}
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current model.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("uuid = ? AND school_id=?", user.ID, user.SchoolID).Take(&current).Error; err != nil {
			return err
		}
		if current.DeactivatedAt != nil || current.PasswordHash != user.PasswordHash {
			return ErrInvalidCredentials
		}
		return tx.Create(&session).Error
	}); err != nil {
		return LoginResult{}, fmt.Errorf("create session: %w", err)
	}

	return LoginResult{Token: token, ExpiresAt: expiresAt}, nil
}

// Logout revokes the supplied token. Missing or already-revoked tokens are successful.
func (s *Service) Logout(ctx context.Context, token string) error {
	identity, err := s.verifySession(token)
	if err != nil {
		return nil
	}
	ctx = tenant.WithSchool(ctx, identity.SchoolID)
	if err := tenant.Session(s.db.WithContext(ctx)).
		Where(identity.Session).
		Delete(&model.Session{}).Error; err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// CurrentUser validates a session and returns all universal divisions plus the
// subset that the user currently heads.
func (s *Service) CurrentUser(ctx context.Context, token string) (Profile, error) {
	identity, err := s.verifySession(token)
	if err != nil {
		return Profile{}, ErrUnauthenticated
	}

	ctx = tenant.WithSchool(ctx, identity.SchoolID)
	db := tenant.DB(s.db, ctx)
	var session model.Session
	query := tenant.Session(db).
		Preload("User", tenant.Direct).
		Where(identity.Session).
		Limit(1).
		Find(&session)
	if query.Error != nil {
		return Profile{}, fmt.Errorf("find session: %w", query.Error)
	}
	if query.RowsAffected == 0 || session.User.ID != identity.UserID || session.User.SchoolID != identity.SchoolID {
		return Profile{}, ErrUnauthenticated
	}

	now := s.now()
	if !session.ExpiresAt.After(now) || session.User.DeactivatedAt != nil {
		// Expired and deactivated sessions are removed eagerly when encountered.
		_ = tenant.Session(db).Where("token_hash = ?", session.TokenHash).Delete(&model.Session{}).Error
		return Profile{}, ErrUnauthenticated
	}

	var school model.School
	if err := db.Where("id=?", identity.SchoolID).Take(&school).Error; err != nil {
		return Profile{}, err
	}
	var divisions []model.Division
	if err := tenant.Direct(db).
		Order("sort_order, code").
		Find(&divisions).Error; err != nil {
		return Profile{}, fmt.Errorf("list universal divisions: %w", err)
	}
	session.User.Divisions = divisions

	var headDivisions []model.Division
	for _, division := range divisions {
		if division.HeadUserID != nil && *division.HeadUserID == session.UserID {
			headDivisions = append(headDivisions, division)
		}
	}

	// Avoid a database write on every request while keeping LastSeenAt useful.
	if now.Sub(session.LastSeenAt) >= 5*time.Minute {
		if err := tenant.Session(db).Model(&model.Session{}).
			Where("token_hash = ?", session.TokenHash).
			UpdateColumn("last_seen_at", now).Error; err != nil {
			return Profile{}, fmt.Errorf("update session activity: %w", err)
		}
	}

	return Profile{
		School:        school,
		User:          session.User,
		Divisions:     divisions,
		HeadDivisions: headDivisions,
	}, nil
}

func truncate(value string, maximum int) string {
	runes := []rune(value)
	if len(runes) <= maximum {
		return value
	}
	return string(runes[:maximum])
}

func mustDummyPasswordHash() []byte {
	hash, err := bcrypt.GenerateFromPassword([]byte("timing-only-password"), bcrypt.DefaultCost)
	if err != nil {
		panic(err)
	}
	return hash
}
