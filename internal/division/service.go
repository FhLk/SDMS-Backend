// Package division provides monitoring and history within an authorized division.
package division

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/auth"
	"github.com/FhLk/SDMS-Backend/internal/authorization"
	"github.com/FhLk/SDMS-Backend/internal/executive"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/tenant"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

var (
	ErrForbidden     = executive.ErrForbidden
	ErrNotFound      = executive.ErrDivisionNotFound
	ErrInvalidFilter = errors.New("invalid division monitoring filter")
)

var bangkok = time.FixedZone("Asia/Bangkok", 7*60*60)

type Service struct {
	db  *gorm.DB
	now func() time.Time
}

func NewService(db *gorm.DB) *Service { return &Service{db: db, now: time.Now} }

type PageFilter struct {
	Limit  int
	Before *uuid.UUID
}

type DashboardFilter struct {
	executive.Filter
	PageFilter
	NearDueDays int
	Status      string // all, near_due, overdue, pending
}

type Topic struct {
	ID               uuid.UUID `json:"topic_id" gorm:"column:uuid"`
	Title            string    `json:"title"`
	DueDate          string    `json:"due_date"`
	IsSecret         bool      `json:"is_secret"`
	RequiredCount    int64     `json:"required_count"`
	SubmittedCount   int64     `json:"submitted_count"`
	OutstandingCount int64     `json:"outstanding_count"`
	Status           string    `json:"status"`
}

type Dashboard struct {
	Division    executive.Division `json:"division"`
	Period      executive.Period   `json:"period"`
	GeneratedAt time.Time          `json:"generated_at"`
	NearDueDays int                `json:"near_due_days"`
	Counts      struct {
		OpenTopicCount int64 `json:"open_topic_count"`
		RequiredCount  int64 `json:"required_count"`
		SubmittedCount int64 `json:"submitted_count"`
		PendingCount   int64 `json:"pending_count"`
		NearDueCount   int64 `json:"near_due_count"`
		OverdueCount   int64 `json:"overdue_count"`
	} `json:"counts"`
	Topics     []Topic    `json:"topics"`
	NextCursor *uuid.UUID `json:"next_cursor"`
}

func resolve(tx *gorm.DB, profile auth.Profile, code string) (model.Division, error) {
	if profile.User.ID == uuid.Nil || (!profile.User.IsExec && len(profile.HeadDivisions) == 0) {
		return model.Division{}, ErrForbidden
	}
	var division model.Division
	if err := tenant.Direct(tx).Where("code = ?", strings.ToLower(strings.TrimSpace(code))).Take(&division).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return division, ErrNotFound
		}
		return division, err
	}
	if !authorization.CanViewDivisionStats(profile, division.ID) {
		return division, ErrForbidden
	}
	return division, nil
}

func pageSize(filter PageFilter) (int, error) {
	if filter.Limit == 0 {
		filter.Limit = 20
	}
	if filter.Limit < 1 || filter.Limit > 100 || (filter.Before != nil && *filter.Before == uuid.Nil) {
		return 0, ErrInvalidFilter
	}
	return filter.Limit, nil
}

// Dashboard counts all open assignments for the period. Topic pages contain
// only outstanding work, ordered by UUID descending with keyset pagination.
// NearDueCount is a subset of PendingCount, including today through N days.
func (s *Service) Dashboard(ctx context.Context, profile auth.Profile, code string, filter DashboardFilter) (Dashboard, error) {
	limit, err := pageSize(filter.PageFilter)
	if err != nil {
		return Dashboard{}, err
	}
	if filter.NearDueDays == 0 {
		filter.NearDueDays = 7
	}
	if filter.Status == "" {
		filter.Status = "all"
	}
	if filter.NearDueDays < 1 || filter.NearDueDays > 30 || (filter.Status != "all" && filter.Status != "near_due" && filter.Status != "overdue" && filter.Status != "pending") {
		return Dashboard{}, ErrInvalidFilter
	}
	if (filter.Year != nil && (*filter.Year < 2400 || *filter.Year > 3000)) || (filter.Semester != nil && *filter.Semester != 1 && *filter.Semester != 2) {
		return Dashboard{}, executive.ErrInvalidFilter
	}
	now := s.now().UTC()
	today := now.In(bangkok).Format("2006-01-02")
	through := now.In(bangkok).AddDate(0, 0, filter.NearDueDays).Format("2006-01-02")
	result := Dashboard{GeneratedAt: now, NearDueDays: filter.NearDueDays, Topics: make([]Topic, 0)}
	err = tenant.DB(s.db, ctx).Transaction(func(tx *gorm.DB) error {
		division, err := resolve(tx, profile, code)
		if err != nil {
			return err
		}
		result.Division = executive.Division{ID: division.ID, Code: division.Code, Name: division.Name, ShortName: division.ShortName}
		var year model.AcademicYear
		query := tenant.Direct(tx)
		if filter.Year == nil {
			query = query.Where("is_current")
		} else {
			query = query.Where("year = ?", *filter.Year)
		}
		if err := query.Take(&year).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				if filter.Year == nil {
					return executive.ErrNoCurrentYear
				}
				return executive.ErrYearNotFound
			}
			return err
		}
		result.Period = executive.Period{Year: year.Year, Semester: filter.Semester}
		base := func() *gorm.DB {
			q := tenant.Direct(tx).Table("topics AS t").Where("t.division_uuid = ? AND t.academic_year_uuid = ? AND t.is_open", division.ID, year.ID).
				Joins("LEFT JOIN topic_assignees AS a ON a.topic_uuid = t.uuid").
				Joins("LEFT JOIN submissions AS s ON s.topic_uuid = a.topic_uuid AND s.user_uuid = a.user_uuid")
			if filter.Semester != nil {
				q = q.Where("t.semester = ?", *filter.Semester)
			}
			return q
		}
		if err := base().Select(`COUNT(DISTINCT t.uuid) AS open_topic_count, COUNT(a.uuid) AS required_count, COUNT(s.uuid) AS submitted_count,
			COUNT(a.uuid) FILTER (WHERE s.uuid IS NULL AND t.due_date >= ?) AS pending_count,
			COUNT(a.uuid) FILTER (WHERE s.uuid IS NULL AND t.due_date BETWEEN ? AND ?) AS near_due_count,
			COUNT(a.uuid) FILTER (WHERE s.uuid IS NULL AND t.due_date < ?) AS overdue_count`, today, today, through, today).Scan(&result.Counts).Error; err != nil {
			return err
		}
		q := base().Select(`t.uuid, t.title, to_char(t.due_date, 'YYYY-MM-DD') AS due_date, t.is_secret,
			COUNT(a.uuid) AS required_count, COUNT(s.uuid) AS submitted_count,
			COUNT(a.uuid) - COUNT(s.uuid) AS outstanding_count,
			CASE WHEN t.due_date < ? THEN 'overdue' WHEN t.due_date <= ? THEN 'near_due' ELSE 'pending' END AS status`, today, through).
			Group("t.uuid").Having("COUNT(a.uuid) > COUNT(s.uuid)")
		switch filter.Status {
		case "near_due":
			q = q.Where("t.due_date BETWEEN ? AND ?", today, through)
		case "overdue":
			q = q.Where("t.due_date < ?", today)
		case "pending":
			q = q.Where("t.due_date > ?", through)
		}
		if filter.Before != nil {
			q = q.Where("t.uuid < ?", *filter.Before)
		}
		if err := q.Order("t.uuid DESC").Limit(limit + 1).Scan(&result.Topics).Error; err != nil {
			return err
		}
		if len(result.Topics) > limit {
			result.Topics = result.Topics[:limit]
			cursor := result.Topics[limit-1].ID
			result.NextCursor = &cursor
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return Dashboard{}, fmt.Errorf("division dashboard: %w", err)
	}
	return result, nil
}

type AuditFilter struct {
	PageFilter
	TopicID *uuid.UUID `gorm:"column:topic_uuid"`
	Action  string
}

type AuditPage struct {
	Items      []model.AuditLog `json:"items"`
	NextCursor *uuid.UUID       `json:"next_cursor"`
}

// AuditLogs never reads account or organization events. A saved division UUID
// preserves access after topic deletion; older events use a surviving topic.
func (s *Service) AuditLogs(ctx context.Context, profile auth.Profile, code string, filter AuditFilter) (AuditPage, error) {
	limit, err := pageSize(filter.PageFilter)
	if err != nil {
		return AuditPage{}, err
	}
	action := strings.TrimSpace(filter.Action)
	if len(action) > 64 || (action != "" && action != "topic.created" && action != "topic.updated" && action != "topic.closed" && action != "topic.reopened" && action != "topic.deleted") || (filter.TopicID != nil && *filter.TopicID == uuid.Nil) {
		return AuditPage{}, ErrInvalidFilter
	}
	result := AuditPage{Items: make([]model.AuditLog, 0)}
	err = tenant.DB(s.db, ctx).Transaction(func(tx *gorm.DB) error {
		division, err := resolve(tx, profile, code)
		if err != nil {
			return err
		}
		q := tenant.Direct(tx).Where("resource = ?", "topic").Where(`metadata->>'division_uuid' = ? OR
			(NOT jsonb_exists(metadata, 'division_uuid') AND EXISTS (SELECT 1 FROM topics t WHERE t.uuid = audit_logs.target_uuid AND t.division_uuid = ?))`, division.ID.String(), division.ID)
		if action != "" {
			q = q.Where("action = ?", action)
		}
		if filter.TopicID != nil {
			q = q.Where("target_uuid = ?", *filter.TopicID)
		}
		if filter.Before != nil {
			q = q.Where("uuid < ?", *filter.Before)
		}
		if err := q.Order("uuid DESC").Limit(limit + 1).Find(&result.Items).Error; err != nil {
			return err
		}
		if len(result.Items) > limit {
			result.Items = result.Items[:limit]
			cursor := result.Items[limit-1].ID
			result.NextCursor = &cursor
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return AuditPage{}, fmt.Errorf("division audit logs: %w", err)
	}
	return result, nil
}
