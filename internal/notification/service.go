// Package notification provides a private, persistent in-app inbox.
package notification

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/tenant"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrInvalid = errors.New("invalid notification filter")
var ErrNotFound = errors.New("notification not found")
var bangkok = time.FixedZone("Asia/Bangkok", 7*60*60)

type Service struct {
	db  *gorm.DB
	now func() time.Time
}

func NewService(db *gorm.DB) *Service { return &Service{db: db, now: time.Now} }

// Deadline events share the topic transaction and contain no answer data.
func RecordDeadlineChange(tx *gorm.DB, topic model.Topic) error {
	return insertEvents(tx, topic.ID, "deadline_changed", "deadline:"+uuid.NewString(), topic.DueDate)
}

func insertEvents(tx *gorm.DB, topicID uuid.UUID, kind, key string, due time.Time) error {
	var users []uuid.UUID
	if err := tx.Table("topic_assignees AS a").Where("u.school_id=? AND a.topic_uuid IN (SELECT uuid FROM topics WHERE school_id=?)", tenant.School(tx), tenant.School(tx)).Select("a.user_uuid").Joins("JOIN accounts u ON u.uuid = a.user_uuid AND u.deactivated_at IS NULL AND NOT u.is_admin").Where("a.topic_uuid = ?", topicID).Scan(&users).Error; err != nil {
		return err
	}
	items := make([]model.Notification, 0, len(users))
	for _, user := range users {
		id, err := uuid.NewV7()
		if err != nil {
			return err
		}
		items = append(items, model.Notification{ID: id, UserID: user, TopicID: topicID, EventKey: key, Kind: kind, DueDate: due, CreatedAt: time.Now().UTC()})
	}
	return saveEvents(tx, items)
}

func saveEvents(tx *gorm.DB, items []model.Notification) error {
	if len(items) == 0 {
		return nil
	}
	return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "user_uuid"}, {Name: "event_key"}}, DoNothing: true}).CreateInBatches(items, 200).Error
}

type Filter struct {
	Limit      int
	Before     *uuid.UUID
	UnreadOnly bool
}
type Item struct {
	ID        uuid.UUID  `json:"notification_id" gorm:"column:uuid"`
	TopicID   uuid.UUID  `json:"topic_id" gorm:"column:topic_uuid"`
	Title     string     `json:"title"`
	Kind      string     `json:"kind"`
	DueDate   string     `json:"due_date"`
	ReadAt    *time.Time `json:"read_at"`
	CreatedAt time.Time  `json:"created_at"`
}
type Page struct {
	Items       []Item     `json:"items"`
	UnreadCount int64      `json:"unread_count"`
	NextCursor  *uuid.UUID `json:"next_cursor"`
}

// Refresh on inbox reads makes reminder generation work without a scheduler.
// Assignment UUIDs and deadline dates make repeated/concurrent reads idempotent.
func (s *Service) refresh(tx *gorm.DB, user uuid.UUID) error {
	var rows []struct {
		TopicID      uuid.UUID `gorm:"column:topic_uuid"`
		AssignmentID uuid.UUID `gorm:"column:assignment_uuid"`
		DueDate      time.Time
		Submitted    bool
	}
	if err := tx.Table("topic_assignees a").Where("t.school_id=? AND u.school_id=t.school_id", tenant.School(tx)).Select("a.topic_uuid,a.uuid AS assignment_uuid,t.due_date,s.uuid IS NOT NULL AS submitted").
		Joins("JOIN topics t ON t.uuid=a.topic_uuid AND t.is_open").Joins("JOIN accounts u ON u.uuid=a.user_uuid AND u.deactivated_at IS NULL AND NOT u.is_admin").
		Joins("LEFT JOIN submissions s ON s.topic_uuid=a.topic_uuid AND s.user_uuid=a.user_uuid").Where("a.user_uuid=?", user).Order("a.uuid").Scan(&rows).Error; err != nil {
		return err
	}
	now := s.now().UTC()
	today := now.In(bangkok).Format("2006-01-02")
	through := now.In(bangkok).AddDate(0, 0, 7).Format("2006-01-02")
	items := make([]model.Notification, 0, len(rows)*2)
	for _, row := range rows {
		events := map[string]string{"assigned": "assigned:" + row.AssignmentID.String()}
		date := row.DueDate.Format("2006-01-02")
		if !row.Submitted {
			if date < today {
				events["overdue"] = "overdue:" + row.AssignmentID.String() + ":" + date
			} else if date <= through {
				events["due_soon"] = "due_soon:" + row.AssignmentID.String() + ":" + date
			}
		}
		for _, kind := range []string{"assigned", "due_soon", "overdue"} {
			key, ok := events[kind]
			if !ok {
				continue
			}
			id, err := uuid.NewV7()
			if err != nil {
				return err
			}
			items = append(items, model.Notification{ID: id, UserID: user, TopicID: row.TopicID, EventKey: key, Kind: kind, DueDate: row.DueDate, CreatedAt: now})
		}
	}
	return saveEvents(tx, items)
}

func visible(tx *gorm.DB, user uuid.UUID, now time.Time) *gorm.DB {
	today := now.In(bangkok).Format("2006-01-02")
	through := now.In(bangkok).AddDate(0, 0, 7).Format("2006-01-02")
	return tx.Table("notifications n").Where("t.school_id=?", tenant.School(tx)).Joins("JOIN topics t ON t.uuid=n.topic_uuid").
		Joins("JOIN topic_assignees a ON a.topic_uuid=n.topic_uuid AND a.user_uuid=n.user_uuid").Where("n.user_uuid=?", user).
		Where(`n.kind IN ('assigned','deadline_changed') OR (t.is_open AND n.due_date=t.due_date AND ((n.kind='due_soon' AND t.due_date BETWEEN ? AND ?) OR (n.kind='overdue' AND t.due_date < ?)) AND NOT EXISTS (SELECT 1 FROM submissions s WHERE s.topic_uuid=n.topic_uuid AND s.user_uuid=n.user_uuid))`, today, through, today)
}
func (s *Service) List(ctx context.Context, user uuid.UUID, filter Filter) (Page, error) {
	if filter.Limit == 0 {
		filter.Limit = 20
	}
	if user == uuid.Nil || filter.Limit < 1 || filter.Limit > 100 || (filter.Before != nil && *filter.Before == uuid.Nil) {
		return Page{}, ErrInvalid
	}
	result := Page{Items: make([]Item, 0)}
	err := tenant.DB(s.db, ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.refresh(tx, user); err != nil {
			return err
		}
		if err := visible(tx, user, s.now()).Where("n.read_at IS NULL").Count(&result.UnreadCount).Error; err != nil {
			return err
		}
		q := visible(tx, user, s.now()).Select("n.uuid,n.topic_uuid,t.title,n.kind,to_char(n.due_date,'YYYY-MM-DD') AS due_date,n.read_at,n.created_at")
		if filter.UnreadOnly {
			q = q.Where("n.read_at IS NULL")
		}
		if filter.Before != nil {
			q = q.Where("n.uuid < ?", *filter.Before)
		}
		if err := q.Order("n.uuid DESC").Limit(filter.Limit + 1).Scan(&result.Items).Error; err != nil {
			return err
		}
		if len(result.Items) > filter.Limit {
			result.Items = result.Items[:filter.Limit]
			cursor := result.Items[filter.Limit-1].ID
			result.NextCursor = &cursor
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	return result, err
}
func (s *Service) Read(ctx context.Context, user, id uuid.UUID) error {
	if user == uuid.Nil || id == uuid.Nil {
		return ErrInvalid
	}
	result := tenant.TopicChild(tenant.DB(s.db, ctx)).Model(&model.Notification{}).Where("uuid=? AND user_uuid=?", id, user).UpdateColumn("read_at", gorm.Expr("COALESCE(read_at, ?)", s.now().UTC()))
	if result.Error != nil {
		return fmt.Errorf("read notification: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}
