package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/FhLk/SDMS-Backend/internal/audit"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/storagecleanup"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

var ErrWrongPassword = errors.New("current password is incorrect")

type UpdateProfileInput struct {
	Prefix    *string `json:"prefix"`
	FirstName *string `json:"first_name"`
	LastName  *string `json:"last_name"`
}
type ChangePasswordInput struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

// Recheck the session after acquiring the account lock; login and administrator
// resets follow the same account-before-session order.
func lockSessionUser(tx *gorm.DB, token string, now time.Time) (model.User, error) {
	if token == "" {
		return model.User{}, ErrUnauthenticated
	}
	var session model.Session
	if err := tx.Where("token_hash = ? AND expires_at > ?", hashToken(token), now).Take(&session).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.User{}, ErrUnauthenticated
		}
		return model.User{}, err
	}
	var user model.User
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("uuid = ? AND deactivated_at IS NULL", session.UserID).Take(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return user, ErrUnauthenticated
		}
		return user, err
	}
	var count int64
	if err := tx.Model(&model.Session{}).Where("uuid = ? AND expires_at > ?", session.ID, now).Count(&count).Error; err != nil {
		return user, err
	}
	if count != 1 {
		return user, ErrUnauthenticated
	}
	return user, nil
}

func (s *Service) UpdateProfile(ctx context.Context, token string, input UpdateProfileInput) (Profile, error) {
	updates := map[string]any{}
	changed := make([]string, 0, 3)
	for _, field := range []struct {
		name     string
		value    *string
		max      int
		required bool
	}{
		{"prefix", input.Prefix, 30, false}, {"first_name", input.FirstName, 120, true}, {"last_name", input.LastName, 120, false},
	} {
		if field.value == nil {
			continue
		}
		value := strings.TrimSpace(*field.value)
		if !utf8.ValidString(value) || utf8.RuneCountInString(value) > field.max || (field.required && value == "") {
			return Profile{}, &ValidationError{Message: fmt.Sprintf("%s is invalid or exceeds %d characters", field.name, field.max)}
		}
		updates[field.name] = value
		changed = append(changed, field.name)
	}
	if len(updates) == 0 {
		return Profile{}, &ValidationError{Message: "at least one of prefix, first_name, or last_name is required"}
	}
	return s.updateProfile(ctx, token, updates, changed, nil)
}

// AvatarKey follows the active directory scope, including inactive accounts
// only for administrators. An empty key also covers unknown accounts.
func (s *Service) AvatarKey(ctx context.Context, viewer Profile, userID uuid.UUID) (string, error) {
	if viewer.User.ID == uuid.Nil {
		return "", ErrUnauthenticated
	}
	if userID == viewer.User.ID {
		return viewer.User.AvatarKey, nil
	}
	query := s.db.WithContext(ctx).Select("avatar_key").Where("uuid = ?", userID)
	if !viewer.User.IsAdmin {
		query = query.Where("deactivated_at IS NULL")
	}
	var user model.User
	err := query.Limit(1).Find(&user).Error
	return user.AvatarKey, err
}

// SwapAvatar accepts only a fresh storage-generated key, or "" for removal.
func (s *Service) SwapAvatar(ctx context.Context, token, key string, store storagecleanup.Remover) (Profile, error) {
	return s.updateProfile(ctx, token, map[string]any{"avatar_key": key}, []string{"avatar"}, store)
}

func (s *Service) updateProfile(ctx context.Context, token string, updates map[string]any, changed []string, store storagecleanup.Remover) (Profile, error) {
	var result Profile
	key, swap := updates["avatar_key"].(string)
	err := storagecleanup.Transaction(ctx, s.db, store, key, func(tx *gorm.DB, enqueue storagecleanup.Enqueue) error {
		user, err := lockSessionUser(tx, token, s.now())
		if err != nil {
			return err
		}
		// Read the previous key under the account lock, including for DELETE.
		if swap && user.AvatarKey != "" && user.AvatarKey != key {
			if err := enqueue(user.AvatarKey); err != nil {
				return err
			}
		}
		tx = tx.WithContext(audit.WithActor(ctx, user.ID, user.DisplayName()))
		if err := tx.Model(&model.User{}).Where("uuid = ?", user.ID).Updates(updates).Error; err != nil {
			return err
		}
		if err := audit.Record(tx, "user.profile_updated", "user", user.ID, map[string]any{"changed_fields": changed}); err != nil {
			return err
		}
		loader := *s
		loader.db = tx
		result, err = loader.CurrentUser(ctx, token)
		return err
	})
	return result, err
}

// Changing a password revokes every session, including the current one.
func (s *Service) ChangePassword(ctx context.Context, token string, input ChangePasswordInput) error {
	if input.CurrentPassword == "" || len(input.CurrentPassword) > 72 {
		return &ValidationError{Message: "current_password is required and must not exceed 72 bytes"}
	}
	if len(input.NewPassword) < 8 || len(input.NewPassword) > 72 || !utf8.ValidString(input.NewPassword) || strings.TrimSpace(input.NewPassword) == "" {
		return &ValidationError{Message: "new_password must be 8-72 bytes and not blank"}
	}
	if input.CurrentPassword == input.NewPassword {
		return &ValidationError{Message: "new_password must differ from current_password"}
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(input.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		user, err := lockSessionUser(tx, token, s.now())
		if err != nil {
			return err
		}
		if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(input.CurrentPassword)) != nil {
			return ErrWrongPassword
		}
		if err := tx.Model(&model.User{}).Where("uuid = ?", user.ID).Update("password_hash", string(hash)).Error; err != nil {
			return err
		}
		if err := tx.Where("user_uuid = ?", user.ID).Delete(&model.Session{}).Error; err != nil {
			return err
		}
		return audit.Record(tx.WithContext(audit.WithActor(ctx, user.ID, user.DisplayName())), "user.password_changed", "user", user.ID, nil)
	})
}
