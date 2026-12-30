// Package admin มี use case สำหรับสร้างผู้ดูแลระบบคนแรก.
package admin

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/FhLk/SDMS-Backend/internal/audit"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/tenant"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

var (
	usernamePattern   = regexp.MustCompile(`^[a-z0-9._-]{3,32}$`)
	ErrUsernameExists = errors.New("username already exists")
)

// CreateInput คือข้อมูลที่จำเป็นสำหรับสร้างบัญชีแอดมิน.
type CreateInput struct {
	Username  string
	Password  string
	Prefix    string
	FirstName string
	LastName  string
	// FullName is retained as a CLI compatibility fallback.
	FullName string
}

// Create ตรวจข้อมูล, hash รหัสผ่านด้วย bcrypt และบันทึกบัญชีแอดมิน.
func Create(ctx context.Context, db *gorm.DB, input CreateInput) (*model.User, error) {
	input.Username = strings.ToLower(strings.TrimSpace(input.Username))
	input.Prefix = strings.TrimSpace(input.Prefix)
	input.FirstName = strings.TrimSpace(input.FirstName)
	input.LastName = strings.TrimSpace(input.LastName)
	input.FullName = strings.TrimSpace(input.FullName)
	if input.FullName != "" && input.Prefix == "" && input.FirstName == "" && input.LastName == "" {
		input.FirstName = input.FullName
		input.FullName = ""
	}

	if err := validate(input); err != nil {
		return nil, err
	}

	var count int64
	if err := tenant.Direct(tenant.DB(db, ctx)).Model(&model.User{}).
		Where("username = ?", input.Username).
		Count(&count).Error; err != nil {
		return nil, fmt.Errorf("check existing username: %w", err)
	}
	if count > 0 {
		return nil, ErrUsernameExists
	}

	passwordHash, err := bcrypt.GenerateFromPassword([]byte(input.Password), bcrypt.DefaultCost)
	if err != nil {
		return nil, fmt.Errorf("hash password: %w", err)
	}

	user := model.User{
		SchoolID:     tenant.ID(ctx),
		Username:     input.Username,
		PasswordHash: string(passwordHash),
		Prefix:       input.Prefix,
		FirstName:    input.FirstName,
		LastName:     input.LastName,
		IsAdmin:      true,
	}
	if err := tenant.DB(db, ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&user).Error; err != nil {
			if errors.Is(err, gorm.ErrDuplicatedKey) {
				return ErrUsernameExists
			}
			return fmt.Errorf("create admin: %w", err)
		}
		return audit.Record(tx, "user.created", "user", user.ID, map[string]any{"is_admin": true, "is_exec": false})
	}); err != nil {
		return nil, err
	}

	return &user, nil
}

func validate(input CreateInput) error {
	if input.FullName != "" && (input.Prefix != "" || input.FirstName != "" || input.LastName != "") {
		return errors.New("full name cannot be combined with structured name fields")
	}
	if err := validateUsername(input.Username); err != nil {
		return err
	}
	if err := validatePassword(input.Password); err != nil {
		return err
	}
	if input.FirstName == "" {
		return errors.New("first name is required")
	}
	return nil
}

// ValidateUsername ใช้กติกา username เดียวกับการสร้างบัญชีผ่าน API
// ให้แพ็กเกจอื่น เช่น การนำเข้าครูจาก check-in ตรวจด้วยเงื่อนไขเดียวกัน.
func ValidateUsername(username string) error {
	return validateUsername(username)
}

func validateUsername(username string) error {
	if !usernamePattern.MatchString(username) {
		return errors.New("username must be 3-32 characters using lowercase letters, numbers, dot, underscore, or hyphen")
	}
	return nil
}

func validatePassword(password string) error {
	if len(password) < 8 {
		return errors.New("password must contain at least 8 characters")
	}
	// bcrypt รับข้อมูลได้สูงสุด 72 bytes; ตรวจล่วงหน้าเพื่อให้ข้อความชัดเจน.
	if len([]byte(password)) > 72 {
		return errors.New("password must not exceed 72 bytes")
	}
	return nil
}
