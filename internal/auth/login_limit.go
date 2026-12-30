package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	maxLoginFailures = 5
	loginWindow      = 15 * time.Minute
)

type LoginLimited struct {
	RetryAfter time.Duration
}

func (*LoginLimited) Error() string { return "too many login attempts" }

// Login serializes password checks only for the same name, across API instances.
// A simultaneous request backs off instead of tying up another DB connection.
func (s *Service) Login(ctx context.Context, input LoginInput) (LoginResult, error) {
	username := strings.ToLower(strings.TrimSpace(input.Username))
	key := hashToken("login:" + username)
	var result LoginResult
	var loginErr error
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var acquired bool
		if err := tx.Raw("SELECT pg_try_advisory_xact_lock(hashtextextended(?, 0))", key).Scan(&acquired).Error; err != nil {
			return err
		}
		if !acquired {
			return &LoginLimited{RetryAfter: time.Second}
		}

		var state model.LoginLimit
		if err := tx.Where("username_hash = ?", key).Limit(1).Find(&state).Error; err != nil {
			return err
		}
		if wait := state.ExpiresAt.Sub(s.now()); len(state.Failures) >= maxLoginFailures && wait > 0 {
			return &LoginLimited{RetryAfter: wait}
		}

		result, loginErr = s.authenticate(tx, username, input)
		if errors.Is(loginErr, ErrInvalidCredentials) {
			state.UsernameHash = key
			if recordFailure(&state, s.now().UTC()) {
				loginErr = &LoginLimited{RetryAfter: loginWindow}
			}
			// Commit the failed attempt before returning the credential error.
			return tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&state).Error
		}
		if loginErr != nil {
			return loginErr
		}
		if state.UsernameHash != "" {
			return tx.Delete(&state).Error
		}
		return nil
	})
	if err != nil {
		return LoginResult{}, fmt.Errorf("login: %w", err)
	}
	return result, loginErr
}

// Keep only failures in the sliding window. The fifth starts a full cooldown.
func recordFailure(state *model.LoginLimit, now time.Time) bool {
	recent := state.Failures[:0]
	for _, at := range state.Failures {
		if at.After(now.Add(-loginWindow)) {
			recent = append(recent, at)
		}
	}
	state.Failures = append(recent, now)
	state.ExpiresAt = now.Add(loginWindow)
	return len(state.Failures) >= maxLoginFailures
}

func (s *Service) CleanupLoginLimits(ctx context.Context) error {
	return s.db.WithContext(ctx).Where("expires_at <= ?", s.now()).Delete(&model.LoginLimit{}).Error
}
