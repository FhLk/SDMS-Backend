package admin

import (
	"context"
	"fmt"
	"strings"

	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/tenant"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type InsightsService struct{ db *gorm.DB }

func NewInsightsService(db *gorm.DB) *InsightsService { return &InsightsService{db: db} }

type Overview struct {
	Users struct {
		Total        int64 `json:"total"`
		Active       int64 `json:"active"`
		Inactive     int64 `json:"inactive"`
		ActiveAdmins int64 `json:"active_admins"`
	} `json:"users"`
	Topics struct {
		Total  int64 `json:"total"`
		Open   int64 `json:"open"`
		Closed int64 `json:"closed"`
	} `json:"topics"`
	Storage struct {
		Files int64 `json:"files"`
		Bytes int64 `json:"bytes"`
	} `json:"storage"`
}

// Overview returns operational counts, without exposing confidential content.
// One statement gives all aggregates the same PostgreSQL snapshot.
func (s *InsightsService) Overview(ctx context.Context) (Overview, error) {
	var counts struct{ TotalUsers, ActiveUsers, InactiveUsers, ActiveAdmins, TotalTopics, OpenTopics, ClosedTopics, Files, Bytes int64 }
	err := tenant.DB(s.db, ctx).Raw(`
		WITH users AS (
			SELECT count(*) AS total_users,
			count(*) FILTER (WHERE deactivated_at IS NULL) AS active_users,
			count(*) FILTER (WHERE deactivated_at IS NOT NULL) AS inactive_users,
			count(*) FILTER (WHERE is_admin AND deactivated_at IS NULL) AS active_admins FROM accounts WHERE school_id=?
		), topic_counts AS (
			SELECT count(*) AS total_topics, count(*) FILTER (WHERE is_open) AS open_topics,
			count(*) FILTER (WHERE NOT is_open) AS closed_topics FROM topics WHERE school_id=?
		), storage AS (
			SELECT count(*) AS files, COALESCE(sum(size_bytes), 0) AS bytes FROM files JOIN topics ON topics.uuid=files.topic_uuid WHERE topics.school_id=? AND files.status <> 'trashed'
		)
		SELECT * FROM users CROSS JOIN topic_counts CROSS JOIN storage
	`, tenant.ID(ctx), tenant.ID(ctx), tenant.ID(ctx)).Scan(&counts).Error
	if err != nil {
		return Overview{}, fmt.Errorf("get admin overview: %w", err)
	}
	var result Overview
	result.Users.Total, result.Users.Active, result.Users.Inactive, result.Users.ActiveAdmins = counts.TotalUsers, counts.ActiveUsers, counts.InactiveUsers, counts.ActiveAdmins
	result.Topics.Total, result.Topics.Open, result.Topics.Closed = counts.TotalTopics, counts.OpenTopics, counts.ClosedTopics
	result.Storage.Files, result.Storage.Bytes = counts.Files, counts.Bytes
	return result, nil
}

type AuditFilter struct {
	ActorID  *uuid.UUID `gorm:"column:actor_uuid"`
	TargetID *uuid.UUID `gorm:"column:target_uuid"`
	Before   *uuid.UUID
	Action   string
	Limit    int
}

type AuditPage struct {
	Items      []model.AuditLog `json:"items"`
	NextCursor *uuid.UUID       `json:"next_cursor"`
}

func (s *InsightsService) ListAuditLogs(ctx context.Context, filter AuditFilter) (AuditPage, error) {
	if filter.Limit == 0 {
		filter.Limit = 50
	}
	if filter.Limit < 1 || filter.Limit > 100 {
		return AuditPage{}, &ValidationError{Field: "limit", Message: "limit must be between 1 and 100"}
	}
	filter.Action = strings.TrimSpace(filter.Action)
	if len(filter.Action) > 64 {
		return AuditPage{}, &ValidationError{Field: "action", Message: "action must not exceed 64 bytes"}
	}
	query := tenant.Direct(tenant.DB(s.db, ctx)).Order("uuid DESC").Limit(filter.Limit + 1)
	if filter.ActorID != nil {
		query = query.Where("actor_uuid = ?", *filter.ActorID)
	}
	if filter.TargetID != nil {
		query = query.Where("target_uuid = ?", *filter.TargetID)
	}
	if filter.Before != nil {
		query = query.Where("uuid < ?", *filter.Before)
	}
	if filter.Action != "" {
		query = query.Where("action = ?", filter.Action)
	}
	page := AuditPage{Items: make([]model.AuditLog, 0)}
	if err := query.Find(&page.Items).Error; err != nil {
		return AuditPage{}, fmt.Errorf("list audit logs: %w", err)
	}
	if len(page.Items) > filter.Limit {
		page.Items = page.Items[:filter.Limit]
		cursor := page.Items[len(page.Items)-1].ID
		page.NextCursor = &cursor
	}
	return page, nil
}
