package admin

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/FhLk/SDMS-Backend/internal/audit"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/tenant"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrUserNotFound     = errors.New("user not found")
	ErrDivisionNotFound = errors.New("division not found")
	ErrLastActiveAdmin  = errors.New("cannot remove the last active administrator")
)

// ValidationError ระบุ field ที่ไม่ผ่าน validation เพื่อให้ HTTP layer
// ตอบ 400 โดยไม่เปิดเผย error ภายในของฐานข้อมูล.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string {
	return e.Message
}

// CreateUserInput คือข้อมูลที่แอดมินใช้สร้างบุคลากรใหม่.
type CreateUserInput struct {
	Username  string
	Password  string
	Prefix    string
	FirstName string
	LastName  string
	// FullName is accepted for backward compatibility and is stored verbatim
	// in first_name when the structured fields are absent.
	FullName string
	IsExec   bool
	IsAdmin  bool
}

// UpdateUserInput ใช้ pointer เพื่อแยก field ที่ไม่ได้ส่งออกจากค่าศูนย์
// เช่น false หรือ slice ว่างที่ผู้เรียกตั้งใจใช้ล้างข้อมูลเดิม.
type UpdateUserInput struct {
	Username  *string
	Prefix    *string
	FirstName *string
	LastName  *string
	// FullName is the legacy replacement form. It cannot be combined with the
	// structured name fields.
	FullName *string
	IsExec   *bool
	IsAdmin  *bool
	IsActive *bool
}

// UserService จัดการข้อมูลบุคลากร ฝ่าย และ session ที่เกี่ยวข้อง.
type UserService struct {
	db  *gorm.DB
	now func() time.Time
}

// NewUserService สร้าง service ที่ใช้ฐานข้อมูลเดียวกับ API.
func NewUserService(db *gorm.DB) *UserService {
	return &UserService{db: db, now: time.Now}
}

// ListUsers คืนบุคลากรทั้งหมด รวมบัญชีที่ปิดใช้งาน เพื่อให้แอดมินเปิดกลับได้.
func (s *UserService) ListUsers(ctx context.Context) ([]model.User, error) {
	users := make([]model.User, 0)
	err := tenant.Direct(tenant.DB(s.db, ctx)).
		Order("accounts.first_name").
		Order("accounts.last_name").
		Order("accounts.username").
		Find(&users).Error
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	if err := attachUniversalDivisions(tenant.DB(s.db, ctx), users); err != nil {
		return nil, err
	}
	return users, nil
}

// ListActiveUsers returns the personnel directory without ever loading
// deactivated accounts into the public read path.
func (s *UserService) ListActiveUsers(ctx context.Context) ([]model.User, error) {
	users := make([]model.User, 0)
	err := tenant.Direct(tenant.DB(s.db, ctx)).
		Where("accounts.deactivated_at IS NULL").
		Order("accounts.first_name").
		Order("accounts.last_name").
		Order("accounts.username").
		Find(&users).Error
	if err != nil {
		return nil, fmt.Errorf("list active users: %w", err)
	}
	if err := attachUniversalDivisions(tenant.DB(s.db, ctx), users); err != nil {
		return nil, err
	}
	return users, nil
}

// CreateUser ตรวจข้อมูล สร้าง bcrypt hash และบันทึกผู้ใช้กับฝ่ายใน transaction เดียว.
func (s *UserService) CreateUser(ctx context.Context, input CreateUserInput) (model.User, error) {
	input = normalizeCreateUserInput(input)
	if err := validateCreateUserInput(input); err != nil {
		return model.User{}, err
	}

	passwordHash, err := bcrypt.GenerateFromPassword([]byte(input.Password), bcrypt.DefaultCost)
	if err != nil {
		return model.User{}, fmt.Errorf("hash user password: %w", err)
	}

	var created model.User
	err = tenant.DB(s.db, ctx).Transaction(func(tx *gorm.DB) error {
		user := model.User{
			SchoolID:     tenant.ID(ctx),
			Username:     input.Username,
			PasswordHash: string(passwordHash),
			Prefix:       input.Prefix,
			FirstName:    input.FirstName,
			LastName:     input.LastName,
			IsExec:       input.IsExec,
			IsAdmin:      input.IsAdmin,
		}
		if err := tx.Create(&user).Error; err != nil {
			if errors.Is(err, gorm.ErrDuplicatedKey) {
				return ErrUsernameExists
			}
			return fmt.Errorf("create user: %w", err)
		}
		loaded, err := findUser(tx, user.ID, false)
		if err != nil {
			return err
		}
		created = loaded
		return audit.Record(tx, "user.created", "user", user.ID, map[string]any{
			"is_admin": user.IsAdmin, "is_exec": user.IsExec,
		})
	})
	if err != nil {
		return model.User{}, err
	}
	return created, nil
}

// UpdateUser แก้เฉพาะ field ที่ส่งมาและคงข้อมูลอื่นไว้ตาม semantics ของ PATCH.
// การปิดบัญชีจะยกเลิก session ส่วนการปิดบัญชีหรือแต่งตั้งเป็นแอดมินจะเอาผู้ใช้
// ออกจากหัวข้อเปิดที่ยังไม่ได้ส่ง แต่ไม่ลบ submission หรือ assignment ที่ส่งแล้ว.
func (s *UserService) UpdateUser(ctx context.Context, userID uuid.UUID, input UpdateUserInput) (model.User, error) {
	input = normalizeUpdateUserInput(input)
	if err := validateUpdateUserInput(input); err != nil {
		return model.User{}, err
	}

	var updated model.User
	err := tenant.DB(s.db, ctx).Transaction(func(tx *gorm.DB) error {
		// Serialize role/activation changes before taking a target row lock.
		// Locking only the target allows two admins to remove each other.
		if input.IsAdmin != nil || input.IsActive != nil {
			if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(current_schema()), hashtext(?))", tenant.ID(ctx).String()).Error; err != nil {
				return fmt.Errorf("lock administrator changes: %w", err)
			}
		}
		current, err := findUser(tx, userID, true)
		if err != nil {
			return err
		}
		removesAdmin := (input.IsAdmin != nil && !*input.IsAdmin) || (input.IsActive != nil && !*input.IsActive)
		if current.IsAdmin && current.DeactivatedAt == nil && removesAdmin {
			var remaining int64
			if err := tenant.Direct(tx).Model(&model.User{}).Where("is_admin AND deactivated_at IS NULL AND uuid <> ?", userID).Count(&remaining).Error; err != nil {
				return fmt.Errorf("count remaining active administrators: %w", err)
			}
			if remaining == 0 {
				return ErrLastActiveAdmin
			}
		}

		updates := make(map[string]any)
		if input.Username != nil {
			updates["username"] = *input.Username
		}
		if input.FullName != nil {
			updates["prefix"] = ""
			updates["first_name"] = *input.FullName
			updates["last_name"] = ""
		} else {
			if input.Prefix != nil {
				updates["prefix"] = *input.Prefix
			}
			if input.FirstName != nil {
				updates["first_name"] = *input.FirstName
			}
			if input.LastName != nil {
				updates["last_name"] = *input.LastName
			}
		}
		if input.IsExec != nil {
			updates["is_exec"] = *input.IsExec
		}
		if input.IsAdmin != nil {
			updates["is_admin"] = *input.IsAdmin
		}
		if input.IsActive != nil {
			if *input.IsActive {
				updates["deactivated_at"] = nil
			} else {
				updates["deactivated_at"] = s.now()
			}
		}

		if len(updates) > 0 {
			if err := tenant.Direct(tx).Model(&model.User{}).Where("uuid = ?", userID).Updates(updates).Error; err != nil {
				if errors.Is(err, gorm.ErrDuplicatedKey) {
					return ErrUsernameExists
				}
				return fmt.Errorf("update user: %w", err)
			}
		}

		if input.IsActive != nil && !*input.IsActive {
			if err := revokeUserSessions(tx, userID); err != nil {
				return err
			}
		}
		if (input.IsActive != nil && !*input.IsActive) || (input.IsAdmin != nil && *input.IsAdmin) {
			if err := removeOpenUnsubmittedAssignments(tx, userID); err != nil {
				return err
			}
		}

		loaded, err := findUser(tx, userID, false)
		if err != nil {
			return err
		}
		updated = loaded
		return audit.Record(tx, "user.updated", "user", userID, map[string]any{
			"changes":        updates,
			"previous_roles": map[string]any{"is_admin": current.IsAdmin, "is_exec": current.IsExec, "is_active": current.DeactivatedAt == nil},
		})
	})
	if err != nil {
		return model.User{}, err
	}
	return updated, nil
}

// ResetPassword เปลี่ยน bcrypt hash และลบ session ทุกตัวของผู้ใช้ใน transaction เดียว.
func (s *UserService) ResetPassword(ctx context.Context, userID uuid.UUID, password string) error {
	if err := validatePassword(password); err != nil {
		return &ValidationError{Field: "password", Message: err.Error()}
	}
	passwordHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash user password: %w", err)
	}

	return tenant.DB(s.db, ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := findUser(tx, userID, true); err != nil {
			return err
		}
		if err := tenant.Direct(tx).Model(&model.User{}).
			Where("uuid = ?", userID).
			Update("password_hash", string(passwordHash)).Error; err != nil {
			return fmt.Errorf("update user password: %w", err)
		}
		if err := revokeUserSessions(tx, userID); err != nil {
			return err
		}
		return audit.Record(tx, "user.password_reset", "user", userID, nil)
	})
}

func normalizeCreateUserInput(input CreateUserInput) CreateUserInput {
	input.Username = strings.ToLower(strings.TrimSpace(input.Username))
	input.Prefix = strings.TrimSpace(input.Prefix)
	input.FirstName = strings.TrimSpace(input.FirstName)
	input.LastName = strings.TrimSpace(input.LastName)
	input.FullName = strings.TrimSpace(input.FullName)
	if input.FullName != "" && input.Prefix == "" && input.FirstName == "" && input.LastName == "" {
		input.FirstName = input.FullName
		input.FullName = ""
	}
	return input
}

func normalizeUpdateUserInput(input UpdateUserInput) UpdateUserInput {
	if input.Username != nil {
		value := strings.ToLower(strings.TrimSpace(*input.Username))
		input.Username = &value
	}
	if input.Prefix != nil {
		value := strings.TrimSpace(*input.Prefix)
		input.Prefix = &value
	}
	if input.FirstName != nil {
		value := strings.TrimSpace(*input.FirstName)
		input.FirstName = &value
	}
	if input.LastName != nil {
		value := strings.TrimSpace(*input.LastName)
		input.LastName = &value
	}
	if input.FullName != nil {
		value := strings.TrimSpace(*input.FullName)
		input.FullName = &value
	}
	return input
}

func validateCreateUserInput(input CreateUserInput) error {
	if input.FullName != "" && (input.Prefix != "" || input.FirstName != "" || input.LastName != "") {
		return &ValidationError{Field: "full_name", Message: "full_name cannot be combined with prefix, first_name, or last_name"}
	}
	if err := validateUsername(input.Username); err != nil {
		return &ValidationError{Field: "username", Message: err.Error()}
	}
	if err := validatePassword(input.Password); err != nil {
		return &ValidationError{Field: "password", Message: err.Error()}
	}
	if err := validateOptionalText("prefix", input.Prefix, 30); err != nil {
		return err
	}
	if err := validateRequiredText("first_name", input.FirstName, 120); err != nil {
		return err
	}
	if err := validateOptionalText("last_name", input.LastName, 120); err != nil {
		return err
	}
	return nil
}

func validateUpdateUserInput(input UpdateUserInput) error {
	if input.Username == nil && input.Prefix == nil && input.FirstName == nil && input.LastName == nil && input.FullName == nil &&
		input.IsExec == nil && input.IsAdmin == nil && input.IsActive == nil {
		return &ValidationError{Field: "request", Message: "at least one field is required"}
	}
	if input.Username != nil {
		if err := validateUsername(*input.Username); err != nil {
			return &ValidationError{Field: "username", Message: err.Error()}
		}
	}
	if input.FullName != nil && (input.Prefix != nil || input.FirstName != nil || input.LastName != nil) {
		return &ValidationError{Field: "full_name", Message: "full_name cannot be combined with prefix, first_name, or last_name"}
	}
	if input.Prefix != nil {
		if err := validateOptionalText("prefix", *input.Prefix, 30); err != nil {
			return err
		}
	}
	if input.FirstName != nil {
		if err := validateRequiredText("first_name", *input.FirstName, 120); err != nil {
			return err
		}
	}
	if input.LastName != nil {
		if err := validateOptionalText("last_name", *input.LastName, 120); err != nil {
			return err
		}
	}
	if input.FullName != nil {
		if err := validateRequiredText("full_name", *input.FullName, 120); err != nil {
			return err
		}
	}
	return nil
}

func validateOptionalText(field, value string, maximum int) error {
	if utf8.RuneCountInString(value) > maximum {
		return &ValidationError{Field: field, Message: fmt.Sprintf("%s must not exceed %d characters", strings.ReplaceAll(field, "_", " "), maximum)}
	}
	return nil
}

func validateRequiredText(field, value string, maximum int) error {
	if value == "" {
		return &ValidationError{Field: field, Message: strings.ReplaceAll(field, "_", " ") + " is required"}
	}
	if utf8.RuneCountInString(value) > maximum {
		return &ValidationError{Field: field, Message: fmt.Sprintf("%s must not exceed %d characters", strings.ReplaceAll(field, "_", " "), maximum)}
	}
	return nil
}

func findUser(db *gorm.DB, userID uuid.UUID, lock bool) (model.User, error) {
	query := tenant.Direct(db)
	if lock {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}

	var user model.User
	if err := query.Where("uuid = ?", userID).Take(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.User{}, ErrUserNotFound
		}
		return model.User{}, fmt.Errorf("find user: %w", err)
	}

	divisions, err := listUniversalDivisions(db)
	if err != nil {
		return model.User{}, err
	}
	user.Divisions = divisions
	return user, nil
}

func listUniversalDivisions(db *gorm.DB) ([]model.Division, error) {
	divisions := make([]model.Division, 0)
	if err := tenant.Direct(db).Order("sort_order, code").Find(&divisions).Error; err != nil {
		return nil, fmt.Errorf("list universal user divisions: %w", err)
	}
	return divisions, nil
}

func attachUniversalDivisions(db *gorm.DB, users []model.User) error {
	divisions, err := listUniversalDivisions(db)
	if err != nil {
		return err
	}
	for index := range users {
		users[index].Divisions = divisions
	}
	return nil
}

func revokeUserSessions(db *gorm.DB, userID uuid.UUID) error {
	if err := tenant.Session(db).Where("user_uuid = ?", userID).Delete(&model.Session{}).Error; err != nil {
		return fmt.Errorf("revoke user sessions: %w", err)
	}
	return nil
}

func removeOpenUnsubmittedAssignments(db *gorm.DB, userID uuid.UUID) error {
	// ใช้ correlated NOT EXISTS เพื่อเก็บ assignment ที่มีคำตอบแล้วไว้
	// จึงไม่ทำให้ประวัติและตัวเลขย้อนหลังของ submission เดิมหายไป.
	result := db.Exec(`
		DELETE FROM topic_assignees AS ta
		USING topics AS t
		WHERE t.school_id = ? AND ta.topic_uuid = t.uuid
		  AND ta.user_uuid = ?
		  AND t.is_open = TRUE
		  AND NOT EXISTS (
			SELECT 1
			FROM submissions AS s
			WHERE s.topic_uuid = ta.topic_uuid
			  AND s.user_uuid = ta.user_uuid
		  )
	`, tenant.School(db), userID)
	if result.Error != nil {
		return fmt.Errorf("remove open topic assignments: %w", result.Error)
	}
	return nil
}
