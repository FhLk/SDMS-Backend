package notification

import (
	"context"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/testutil"
	"github.com/google/uuid"
	"sync"
	"testing"
	"time"
)

func TestNotificationPrivacyDedupAndDateBoundariesWithPostgreSQL(t *testing.T) {
	db := testutil.PostgreSQL(t)
	ctx := context.Background()
	users := []model.User{{Username: "one", FirstName: "One", PasswordHash: "test"}, {Username: "two", FirstName: "Two", PasswordHash: "test"}}
	if err := db.Create(&users).Error; err != nil {
		t.Fatal(err)
	}
	var division model.Division
	if err := db.First(&division).Error; err != nil {
		t.Fatal(err)
	}
	var year model.AcademicYear
	if err := db.Where("is_current").Take(&year).Error; err != nil {
		t.Fatal(err)
	}
	create := func(title, date string) model.Topic {
		t.Helper()
		due, err := time.Parse("2006-01-02", date)
		if err != nil {
			t.Fatal(err)
		}
		work := model.Topic{DivisionUUID: division.UUID, AcademicYearUUID: year.UUID, Semester: 1, CreatedByUUID: users[0].UUID, Title: title, DueDate: due, IsSecret: true}
		if err := db.Create(&work).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&model.TopicAssignee{TopicUUID: work.UUID, UserUUID: users[0].UUID}).Error; err != nil {
			t.Fatal(err)
		}
		return work
	}
	create("Due today", "2026-12-10")
	create("Due in seven days", "2026-12-17")
	create("Later", "2026-12-18")
	past := create("Overdue", "2026-12-09")
	s := NewService(db)
	s.now = func() time.Time { return time.Date(2026, 12, 9, 17, 0, 0, 0, time.UTC) }
	var wg sync.WaitGroup
	results := make(chan error, 3)
	for range 3 {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := s.List(ctx, users[0].UUID, Filter{}); results <- err }()
	}
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	page, err := s.List(ctx, users[0].UUID, Filter{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if page.UnreadCount != 7 || page.NextCursor == nil {
		t.Fatalf("counts/pagination: %+v", page)
	}
	seen := map[uuid.UUID]bool{}
	kinds := map[string]int{}
	for {
		for _, item := range page.Items {
			if seen[item.UUID] {
				t.Fatal("duplicate page entry")
			}
			seen[item.UUID] = true
			kinds[item.Kind]++
		}
		if page.NextCursor == nil {
			break
		}
		page, err = s.List(ctx, users[0].UUID, Filter{Limit: 2, Before: page.NextCursor})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(seen) != 7 || kinds["assigned"] != 4 || kinds["due_soon"] != 2 || kinds["overdue"] != 1 {
		t.Fatalf("notifications: %v", kinds)
	}
	other, err := s.List(ctx, users[1].UUID, Filter{})
	if err != nil || len(other.Items) != 0 || other.UnreadCount != 0 {
		t.Fatal("secret assignment leaked")
	}
	// Removing assignment hides history and prevents future reminders.
	if err := db.Where("topic_uuid=?", past.UUID).Delete(&model.TopicAssignee{}).Error; err != nil {
		t.Fatal(err)
	}
	page, err = s.List(ctx, users[0].UUID, Filter{})
	if err != nil || page.UnreadCount != 5 {
		t.Fatalf("revoked notifications remain: %+v %v", page, err)
	}
}
