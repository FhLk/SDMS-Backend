package executive

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/auth"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/submission"
	"github.com/FhLk/SDMS-Backend/internal/testutil"
	"github.com/google/uuid"
	"gorm.io/datatypes"
)

func TestExecutiveReportAuthorizationAndValidation(t *testing.T) {
	service := NewService(nil)
	for _, user := range []model.User{{}, {UUIDModel: model.UUIDModel{UUID: uuid.New()}}, {UUIDModel: model.UUIDModel{UUID: uuid.New()}, IsAdmin: true}} {
		if _, err := service.Report(context.Background(), auth.Profile{User: user}, Filter{}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("unauthorized report: %v", err)
		}
	}
	profile := auth.Profile{User: model.User{UUIDModel: model.UUIDModel{UUID: uuid.New()}, IsExec: true}}
	zero, tooLarge := int16(0), int16(3001)
	for _, filter := range []Filter{{Year: &zero}, {Year: &tooLarge}, {Semester: &zero}} {
		if _, err := service.Report(context.Background(), profile, filter); !errors.Is(err, ErrInvalidFilter) {
			t.Fatalf("invalid report filter: %v", err)
		}
	}
}

func TestExecutiveHistoricalReportWithPostgreSQL(t *testing.T) {
	db := testutil.PostgreSQL(t)
	ctx := context.Background()
	if err := db.Model(&model.AcademicYear{}).Where("is_current").Update("is_current", false).Error; err != nil {
		t.Fatal(err)
	}
	years := []model.AcademicYear{{Year: 2700, CurrentSemester: 2}, {Year: 2701, CurrentSemester: 2, IsCurrent: true}}
	if err := db.Create(&years).Error; err != nil {
		t.Fatal(err)
	}
	users := []model.User{
		{Username: "executive", FirstName: "ผู้บริหาร", PasswordHash: "test", IsExec: true},
		{Username: "teacher-one", FirstName: "ครูหนึ่ง", PasswordHash: "test"},
		{Username: "teacher-two", FirstName: "ครูสอง", PasswordHash: "test"},
		{Username: "teacher-three", FirstName: "ครูสาม", PasswordHash: "test"},
	}
	if err := db.Create(&users).Error; err != nil {
		t.Fatal(err)
	}
	var divisions []model.Division
	if err := db.Order("sort_order").Find(&divisions).Error; err != nil {
		t.Fatal(err)
	}
	createTopic := func(division, year int, semester int16, open, secret bool, due string, assignees []int, submitted []string) model.Topic {
		t.Helper()
		date, err := time.Parse("2006-01-02", due)
		if err != nil {
			t.Fatal(err)
		}
		topic := model.Topic{DivisionUUID: divisions[division].UUID, AcademicYearUUID: years[year].UUID, Semester: semester,
			Title: "หัวข้อลับที่ไม่ควรอยู่ในรายงาน", DueDate: date, IsSecret: secret, CreatedByUUID: users[0].UUID}
		if err := db.Create(&topic).Error; err != nil {
			t.Fatal(err)
		}
		if !open {
			if err := db.Model(&topic).Update("is_open", false).Error; err != nil {
				t.Fatal(err)
			}
		}
		for index, user := range assignees {
			if err := db.Create(&model.TopicAssignee{TopicUUID: topic.UUID, UserUUID: users[user].UUID}).Error; err != nil {
				t.Fatal(err)
			}
			if index < len(submitted) && submitted[index] != "" {
				at, err := time.Parse(time.RFC3339, submitted[index])
				if err != nil {
					t.Fatal(err)
				}
				if err := db.Create(&model.Submission{TopicUUID: topic.UUID, UserUUID: users[user].UUID, SubmittedAt: at, Values: datatypes.JSON(`{}`)}).Error; err != nil {
					t.Fatal(err)
				}
			}
		}
		return topic
	}
	createTopic(0, 1, 2, true, false, "2026-12-09", []int{1, 2, 3}, []string{"2026-12-09T16:59:59Z", "2026-12-09T17:00:00Z"})
	closed := createTopic(0, 1, 2, false, true, "2026-12-11", []int{1}, nil)
	createTopic(1, 1, 2, true, false, "2026-12-11", nil, nil)
	createTopic(0, 1, 1, false, false, "2026-10-01", []int{3}, []string{"2026-10-01T00:00:00Z"})
	createTopic(1, 0, 2, false, false, "2025-12-01", []int{1}, []string{"2025-12-01T00:00:00Z"})
	deactivated := time.Now()
	if err := db.Model(&users[3]).Update("deactivated_at", deactivated).Error; err != nil {
		t.Fatal(err)
	}
	service := NewService(db)
	service.now = func() time.Time { return time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC) }
	profile := auth.Profile{User: users[0]}
	semester := int16(2)
	report, err := service.Report(ctx, profile, Filter{Semester: &semester})
	if err != nil {
		t.Fatal(err)
	}
	metrics := report.School.Current
	if metrics.TopicCount != 3 || metrics.RequiredCount != 4 || metrics.SubmittedCount != 2 || metrics.OnTimeCount != 1 || metrics.LateCount != 1 || metrics.PendingCount != 1 || metrics.OverdueCount != 1 {
		t.Fatalf("current metrics: %+v", metrics)
	}
	if metrics.SubmissionRate == nil || *metrics.SubmissionRate != 50 || metrics.OnTimeRate == nil || *metrics.OnTimeRate != 25 {
		t.Fatalf("rates: %+v", metrics)
	}
	if report.School.SubmissionRateChange == nil || *report.School.SubmissionRateChange != -50 {
		t.Fatalf("comparison: %+v", report.School)
	}
	if report.Period.Year != 2701 || report.PreviousPeriod.Year != 2701 || *report.PreviousPeriod.Semester != 1 {
		t.Fatalf("periods: %+v / %+v", report.Period, report.PreviousPeriod)
	}
	if len(report.Trend) != 4 || report.Trend[0].Year != 2700 || report.Trend[0].Semester != 1 || report.Trend[3].School.SubmittedCount != 2 {
		t.Fatalf("trend: %+v", report.Trend)
	}
	if len(report.Divisions) != 4 || report.Divisions[1].Current.TopicCount != 1 || report.Divisions[1].Current.SubmissionRate != nil || report.Divisions[2].Current.SubmissionRate != nil {
		t.Fatalf("zero-base divisions: %+v", report.Divisions)
	}
	head := auth.Profile{User: users[1], HeadDivisions: divisions[:1]}
	scoped, err := service.ReportForDivision(ctx, head, divisions[0].Code, Filter{Semester: &semester})
	if err != nil {
		t.Fatal(err)
	}
	if scoped.ScopeDivision == nil || scoped.ScopeDivision.UUID != divisions[0].UUID || len(scoped.Divisions) != 1 || scoped.School.Current.TopicCount != 2 || scoped.School.Previous.RequiredCount != 1 || *scoped.School.Previous.SubmissionRate != 100 {
		t.Fatalf("division historical comparison: %+v", scoped)
	}
	if scoped.Trend[1].School.RequiredCount != 0 || scoped.Trend[3].School.RequiredCount != 4 {
		t.Fatalf("division trend includes another division: %+v", scoped.Trend)
	}
	annual, err := service.Report(ctx, profile, Filter{Year: &years[1].Year})
	if err != nil {
		t.Fatal(err)
	}
	if annual.School.Current.TopicCount != 4 || annual.School.Current.RequiredCount != 5 || *annual.School.Current.SubmissionRate != 60 || annual.PreviousPeriod.Year != 2700 || annual.PreviousPeriod.Semester != nil || *annual.School.Previous.SubmissionRate != 100 {
		t.Fatalf("annual: %+v", annual)
	}
	firstSemester := int16(1)
	first, err := service.Report(ctx, profile, Filter{Year: &years[1].Year, Semester: &firstSemester})
	if err != nil || first.PreviousPeriod.Year != 2700 || *first.PreviousPeriod.Semester != 2 {
		t.Fatalf("cross-year comparison: %+v, %v", first.PreviousPeriod, err)
	}
	// Executives can retrieve pending names without gaining topic edit rights.
	pending, err := submission.NewService(db, nil).ListPendingNames(ctx, closed.UUID, profile)
	if err != nil || len(pending) != 1 || pending[0].UUID != users[1].UUID {
		t.Fatalf("executive pending names: %+v, %v", pending, err)
	}
	missing := int16(2900)
	if _, err := service.Report(ctx, profile, Filter{Year: &missing}); !errors.Is(err, ErrYearNotFound) {
		t.Fatalf("unknown year: %v", err)
	}
	if err := db.Model(&model.AcademicYear{}).Where("is_current").Update("is_current", false).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.Report(ctx, profile, Filter{}); !errors.Is(err, ErrNoCurrentYear) {
		t.Fatalf("no current year: %v", err)
	}
}

func TestSchoolRateUsesAssignmentTotals(t *testing.T) {
	divisions := []model.Division{{UUIDModel: model.UUIDModel{UUID: uuid.New()}}, {UUIDModel: model.UUIDModel{UUID: uuid.New()}}}
	semester := int16(1)
	period := Period{Year: 2701, Semester: &semester}
	rows := []aggregate{
		{Year: 2701, Semester: 1, DivisionUUID: divisions[0].UUID, Metrics: Metrics{RequiredCount: 2, SubmittedCount: 1}},
		{Year: 2701, Semester: 1, DivisionUUID: divisions[1].UUID, Metrics: Metrics{RequiredCount: 8, SubmittedCount: 8}},
	}
	report := buildReport(period, previousPeriod(period), []Period{period}, divisions, rows, time.Now())
	if report.School.Current.SubmissionRate == nil || *report.School.Current.SubmissionRate != 90 {
		t.Fatalf("school rate must be 9/10: %+v", report.School.Current)
	}
	if report.School.SubmissionRateChange != nil {
		t.Fatal("change must be null when previous period has no assignments")
	}
}
