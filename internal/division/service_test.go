package division

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/audit"
	"github.com/FhLk/SDMS-Backend/internal/auth"
	"github.com/FhLk/SDMS-Backend/internal/executive"
	"github.com/FhLk/SDMS-Backend/internal/home"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/testutil"
	"github.com/FhLk/SDMS-Backend/internal/topic"
	"github.com/google/uuid"
	"github.com/xuri/excelize/v2"
)

func TestDivisionMonitoringScopeAndHistoryWithPostgreSQL(t *testing.T) {
	db := testutil.PostgreSQL(t)
	users := []model.User{
		{Username: "head", FirstName: "หัวหน้าฝ่าย", PasswordHash: "test"},
		{Username: "teacher", FirstName: "ครู", PasswordHash: "test"},
		{Username: "other", FirstName: "อื่น", PasswordHash: "test"},
	}
	if err := db.Create(&users).Error; err != nil {
		t.Fatal(err)
	}
	var divisions []model.Division
	if err := db.Order("sort_order").Find(&divisions).Error; err != nil {
		t.Fatal(err)
	}
	profile := auth.Profile{User: users[0], HeadDivisions: divisions[:1]}
	ctx := audit.WithActor(context.Background(), users[0].UUID, "หัวหน้าฝ่าย")
	var year model.AcademicYear
	if err := db.Where("is_current").Take(&year).Error; err != nil {
		t.Fatal(err)
	}
	topics := topic.NewService(db)
	assignees := []uuid.UUID{users[1].UUID, users[2].UUID}
	create := func(division int, title, due string) model.Topic {
		t.Helper()
		value, err := topics.Create(ctx, topic.CreateInput{DivisionUUID: divisions[division].UUID, CreatedByUUID: users[0].UUID,
			Title: title, DueDate: due, IsSecret: true, AssigneeUUIDs: &assignees, Fields: []topic.FieldInput{{Type: model.FieldText, Label: "คำตอบ"}}})
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	// Midnight in Bangkok is still the previous UTC day.
	now := time.Date(2026, 12, 9, 17, 0, 0, 0, time.UTC)
	near := create(0, "Own confidential topic", "2026-12-10")
	create(0, "Near boundary", "2026-12-17")
	create(0, "Later", "2026-12-18")
	overdue := create(0, "Overdue", "2026-12-09")
	closed := create(0, "Closed", "2026-12-09")
	if _, err := topics.SetOpen(ctx, closed.UUID, false); err != nil {
		t.Fatal(err)
	}
	other := create(1, "Other division secret", "2026-12-09")
	if err := db.Create(&model.Submission{TopicUUID: near.UUID, UserUUID: users[1].UUID, SubmittedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	// Inactive assignees remain in historical and operational snapshots.
	if err := db.Model(&users[2]).Update("deactivated_at", now).Error; err != nil {
		t.Fatal(err)
	}
	service := NewService(db)
	service.now = func() time.Time { return now }
	filter := DashboardFilter{PageFilter: PageFilter{Limit: 2}}
	dashboard, err := service.Dashboard(ctx, profile, divisions[0].Code, filter)
	if err != nil {
		t.Fatal(err)
	}
	c := dashboard.Counts
	if c.OpenTopicCount != 4 || c.RequiredCount != 8 || c.SubmittedCount != 1 || c.PendingCount != 5 || c.NearDueCount != 3 || c.OverdueCount != 2 {
		t.Fatalf("counts: %+v", c)
	}
	if len(dashboard.Topics) != 2 || dashboard.NextCursor == nil {
		t.Fatalf("pagination: %+v", dashboard)
	}
	seen := map[uuid.UUID]bool{}
	for {
		for _, value := range dashboard.Topics {
			if seen[value.UUID] || value.UUID == other.UUID || value.UUID == closed.UUID {
				t.Fatal("duplicate or out-of-scope topic")
			}
			seen[value.UUID] = true
		}
		if dashboard.NextCursor == nil {
			break
		}
		filter.Before = dashboard.NextCursor
		dashboard, err = service.Dashboard(ctx, profile, divisions[0].Code, filter)
		if err != nil {
			t.Fatal(err)
		}
		if dashboard.Counts != c {
			t.Fatal("pagination changed summary counts")
		}
	}
	if len(seen) != 4 {
		t.Fatalf("topics: %v", seen)
	}
	for status, expected := range map[string]int{"near_due": 2, "overdue": 1, "pending": 1} {
		value, err := service.Dashboard(ctx, profile, divisions[0].Code, DashboardFilter{Status: status})
		if err != nil || len(value.Topics) != expected {
			t.Fatalf("status %s: %+v, %v", status, value, err)
		}
		for _, item := range value.Topics {
			if item.Status != status {
				t.Fatal("wrong due status")
			}
		}
	}
	for _, p := range []auth.Profile{{}, {User: users[1]}, {User: model.User{UUIDModel: users[1].UUIDModel, IsAdmin: true}}} {
		if _, err := service.Dashboard(ctx, p, divisions[0].Code, DashboardFilter{}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("unauthorized dashboard: %v", err)
		}
		if _, err := service.AuditLogs(ctx, p, divisions[0].Code, AuditFilter{}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("unauthorized history: %v", err)
		}
	}
	if _, err := service.Dashboard(ctx, profile, divisions[1].Code, DashboardFilter{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross division: %v", err)
	}
	if _, err := service.AuditLogs(ctx, profile, divisions[1].Code, AuditFilter{TopicUUID: &other.UUID}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross division history: %v", err)
	}
	for _, bad := range []DashboardFilter{{NearDueDays: 31}, {Status: "bad"}, {PageFilter: PageFilter{Limit: 101}}} {
		if _, err := service.Dashboard(ctx, profile, divisions[0].Code, bad); !errors.Is(err, ErrInvalidFilter) {
			t.Fatalf("bad filter: %v", err)
		}
	}

	// Reports contain closed topics, but no cross-division total or trend rows.
	reports := executive.NewService(db)
	report, err := reports.ReportForDivision(ctx, profile, divisions[0].Code, executive.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if report.ScopeDivision == nil || len(report.Divisions) != 1 || report.School.Current.TopicCount != 5 || report.School.Current.RequiredCount != 10 {
		t.Fatalf("scoped report: %+v", report)
	}
	for _, point := range report.Trend {
		if len(point.Divisions) != 1 || point.Divisions[0].Division.UUID != divisions[0].UUID {
			t.Fatal("trend scope leak")
		}
	}
	if _, err := reports.ReportForDivision(ctx, profile, divisions[1].Code, executive.Filter{}); !errors.Is(err, executive.ErrForbidden) {
		t.Fatalf("cross division report: %v", err)
	}
	content, err := executive.ExportXLSX(report)
	if err != nil {
		t.Fatal(err)
	}
	book, err := excelize.OpenReader(bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	for _, sheet := range book.GetSheetList() {
		rows, err := book.GetRows(sheet)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			for _, cell := range row {
				if strings.Contains(cell, divisions[1].Name) || strings.Contains(cell, "ทั้งโรงเรียน") {
					t.Fatalf("export scope leak: %s", cell)
				}
			}
		}
	}
	book.Close()
	content, err = executive.ExportPDF(report)
	if err != nil || !bytes.HasPrefix(content, []byte("%PDF-")) {
		t.Fatalf("division PDF: %v", err)
	}

	// Legacy events are visible only while their topic can establish ownership.
	if err := audit.Record(db.WithContext(ctx), "topic.updated", "topic", near.UUID, nil); err != nil {
		t.Fatal(err)
	}
	if err := audit.Record(db.WithContext(ctx), "user.updated", "user", users[1].UUID, map[string]any{"division_uuid": divisions[0].UUID}); err != nil {
		t.Fatal(err)
	}
	if err := audit.Record(db.WithContext(ctx), "topic.deleted", "topic", uuid.New(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := topics.SetOpen(ctx, overdue.UUID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := topics.SetOpen(ctx, overdue.UUID, true); err != nil {
		t.Fatal(err)
	}
	title := "Updated confidential title"
	if _, err := topics.Update(ctx, overdue.UUID, topic.UpdateInput{Title: &title}); err != nil {
		t.Fatal(err)
	}
	if err := topics.Delete(ctx, overdue.UUID); err != nil {
		t.Fatal(err)
	}
	page, err := service.AuditLogs(ctx, profile, divisions[0].Code, AuditFilter{PageFilter: PageFilter{Limit: 2}})
	if err != nil {
		t.Fatal(err)
	}
	historySeen := map[uuid.UUID]bool{}
	actions := map[string]bool{}
	for {
		for _, event := range page.Items {
			if historySeen[event.UUID] || event.Resource != "topic" || event.TargetUUID == nil || *event.TargetUUID == other.UUID {
				t.Fatalf("history scope: %+v", event)
			}
			if event.ActorUUID == nil || *event.ActorUUID != users[0].UUID || strings.Contains(string(event.Metadata), "confidential") {
				t.Fatal("audit privacy or actor failure")
			}
			historySeen[event.UUID] = true
			if *event.TargetUUID == overdue.UUID {
				actions[event.Action] = true
			}
		}
		if page.NextCursor == nil {
			break
		}
		page, err = service.AuditLogs(ctx, profile, divisions[0].Code, AuditFilter{PageFilter: PageFilter{Limit: 2, Before: page.NextCursor}})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, action := range []string{"topic.created", "topic.updated", "topic.closed", "topic.reopened", "topic.deleted"} {
		if !actions[action] {
			t.Fatalf("deleted topic lost %s", action)
		}
	}
	filtered, err := service.AuditLogs(ctx, profile, divisions[0].Code, AuditFilter{TopicUUID: &overdue.UUID, Action: "topic.deleted"})
	if err != nil || len(filtered.Items) != 1 {
		t.Fatalf("history filter: %+v, %v", filtered, err)
	}
	filtered, err = service.AuditLogs(ctx, profile, divisions[0].Code, AuditFilter{TopicUUID: &other.UUID})
	if err != nil || len(filtered.Items) != 0 {
		t.Fatal("cross-division topic filter bypass")
	}

	homepage, err := home.NewService(db).Get(ctx, profile)
	if err != nil || homepage.Overview == nil || homepage.Overview.Scope != "division" || len(homepage.Overview.Divisions) != 1 || homepage.Overview.Divisions[0].Division.UUID != divisions[0].UUID {
		t.Fatalf("head homepage scope: %+v, %v", homepage.Overview, err)
	}
	execProfile := auth.Profile{User: model.User{UUIDModel: users[0].UUIDModel, IsExec: true}}
	homepage, err = home.NewService(db).Get(ctx, execProfile)
	if err != nil || homepage.Overview == nil || homepage.Overview.Scope != "school" || len(homepage.Overview.Divisions) != len(divisions) {
		t.Fatal("executive homepage lost school scope")
	}
}
