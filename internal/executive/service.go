// Package executive provides school-wide historical submission reports.
package executive

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/auth"
	"github.com/FhLk/SDMS-Backend/internal/authorization"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/tenant"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

var (
	ErrForbidden        = errors.New("executive report access is forbidden")
	ErrInvalidFilter    = errors.New("invalid executive report filter")
	ErrYearNotFound     = errors.New("academic year not found")
	ErrNoCurrentYear    = errors.New("current academic year is not set")
	ErrDivisionNotFound = errors.New("report division not found")
)

var bangkok = time.FixedZone("Asia/Bangkok", 7*60*60)

type Filter struct {
	Year     *int16
	Semester *int16
}

type Period struct {
	Year     int16  `json:"year"`
	Semester *int16 `json:"semester"`
}

// Rates are percentages (0-100), or null when no assignments exist.
// Pending and overdue partition the unsubmitted assignments.
type Metrics struct {
	TopicCount     int64    `json:"topic_count"`
	RequiredCount  int64    `json:"required_count"`
	SubmittedCount int64    `json:"submitted_count"`
	OnTimeCount    int64    `json:"on_time_count"`
	LateCount      int64    `json:"late_count"`
	PendingCount   int64    `json:"pending_count"`
	OverdueCount   int64    `json:"overdue_count"`
	SubmissionRate *float64 `json:"submission_rate"`
	OnTimeRate     *float64 `json:"on_time_rate"`
}

type Comparison struct {
	Current              Metrics  `json:"current"`
	Previous             Metrics  `json:"previous"`
	SubmissionRateChange *float64 `json:"submission_rate_change"`
}

type Division struct {
	ID        uuid.UUID `json:"division_id" gorm:"column:uuid"`
	Code      string    `json:"code"`
	Name      string    `json:"name"`
	ShortName string    `json:"short_name"`
}

type DivisionComparison struct {
	Division Division `json:"division"`
	Comparison
}

type DivisionMetrics struct {
	Division Division `json:"division"`
	Metrics  Metrics  `json:"metrics"`
}

type TrendPeriod struct {
	Year      int16             `json:"year"`
	Semester  int16             `json:"semester"`
	School    Metrics           `json:"school"`
	Divisions []DivisionMetrics `json:"divisions"`
}

type Report struct {
	// ScopeDivision is set only for division reports. School then holds the
	// scoped total internally, so the shared exporters never receive other data.
	ScopeDivision  *Division            `json:"-"`
	Period         Period               `json:"period"`
	PreviousPeriod Period               `json:"previous_period"`
	GeneratedAt    time.Time            `json:"generated_at"`
	School         Comparison           `json:"school"`
	Divisions      []DivisionComparison `json:"divisions"`
	Trend          []TrendPeriod        `json:"trend"`
}

type Service struct {
	db  *gorm.DB
	now func() time.Time
}

func NewService(db *gorm.DB) *Service { return &Service{db: db, now: time.Now} }

type aggregate struct {
	Year       int16
	Semester   int16
	DivisionID uuid.UUID `gorm:"column:division_uuid"`
	Metrics    `gorm:"embedded"`
}

// Report includes open and closed topics. All queries share one read-only
// snapshot; inactive users retain their historical assignments/submissions.
func (s *Service) Report(ctx context.Context, profile auth.Profile, filter Filter) (Report, error) {
	if !authorization.CanViewExecutiveReports(profile) {
		return Report{}, ErrForbidden
	}
	return s.report(ctx, profile, filter, "")
}

// ReportForDivision uses the same calculations, with scope applied in SQL.
func (s *Service) ReportForDivision(ctx context.Context, profile auth.Profile, code string, filter Filter) (Report, error) {
	if profile.User.ID == uuid.Nil || (!profile.User.IsExec && len(profile.HeadDivisions) == 0) {
		return Report{}, ErrForbidden
	}
	code = strings.ToLower(strings.TrimSpace(code))
	if code == "" {
		return Report{}, ErrDivisionNotFound
	}
	return s.report(ctx, profile, filter, code)
}

func (s *Service) report(ctx context.Context, profile auth.Profile, filter Filter, code string) (Report, error) {
	if filter.Year != nil && (*filter.Year < 2400 || *filter.Year > 3000) {
		return Report{}, ErrInvalidFilter
	}
	if filter.Semester != nil && *filter.Semester != 1 && *filter.Semester != 2 {
		return Report{}, ErrInvalidFilter
	}
	now := s.now().UTC()
	var result Report
	err := tenant.DB(s.db, ctx).Transaction(func(tx *gorm.DB) error {
		aggregateDB := tx
		var divisions []model.Division
		divisionQuery := tenant.Direct(tx).Order("sort_order, code")
		if code != "" {
			divisionQuery = divisionQuery.Where("code = ?", code)
		}
		if err := divisionQuery.Find(&divisions).Error; err != nil {
			return err
		}
		if code != "" {
			if len(divisions) == 0 {
				return ErrDivisionNotFound
			}
			if !authorization.CanViewDivisionStats(profile, divisions[0].ID) {
				return ErrForbidden
			}
			aggregateDB = tx.Where("t.division_uuid = ?", divisions[0].ID)
		}
		var year model.AcademicYear
		query := tenant.Direct(tx)
		if filter.Year == nil {
			query = query.Where("is_current = TRUE")
		} else {
			query = query.Where("year = ?", *filter.Year)
		}
		if err := query.Take(&year).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				if filter.Year == nil {
					return ErrNoCurrentYear
				}
				return ErrYearNotFound
			}
			return fmt.Errorf("find executive report year: %w", err)
		}
		period := Period{Year: year.Year, Semester: filter.Semester}
		previous := previousPeriod(period)
		endSemester := int16(2)
		if filter.Semester != nil {
			endSemester = *filter.Semester
		}
		trendPeriods := make([]Period, 4)
		cursor := Period{Year: period.Year, Semester: &endSemester}
		for index := 3; index >= 0; index-- {
			trendPeriods[index] = cursor
			cursor = previousPeriod(cursor)
		}
		minYear := trendPeriods[0].Year
		if previous.Year < minYear {
			minYear = previous.Year
		}
		rows, err := aggregatePeriods(aggregateDB, minYear, period.Year, now)
		if err != nil {
			return err
		}
		result = buildReport(period, previous, trendPeriods, divisions, rows, now)
		if code != "" {
			division := publicDivision(divisions[0])
			result.ScopeDivision = &division
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	return result, err
}

func previousPeriod(period Period) Period {
	if period.Semester == nil {
		return Period{Year: period.Year - 1}
	}
	semester := int16(1)
	if *period.Semester == 1 {
		semester = 2
		return Period{Year: period.Year - 1, Semester: &semester}
	}
	return Period{Year: period.Year, Semester: &semester}
}

func aggregatePeriods(db *gorm.DB, minYear, maxYear int16, now time.Time) ([]aggregate, error) {
	rows := make([]aggregate, 0)
	today := now.In(bangkok).Format("2006-01-02")
	err := tenant.Direct(db).Table("topics AS t").Select(`
		y.year, t.semester, t.division_uuid,
		COUNT(DISTINCT t.uuid) AS topic_count,
		COUNT(a.uuid) AS required_count,
		COUNT(s.uuid) AS submitted_count,
		COUNT(s.uuid) FILTER (WHERE (s.submitted_at AT TIME ZONE 'Asia/Bangkok')::date <= t.due_date) AS on_time_count,
		COUNT(s.uuid) FILTER (WHERE (s.submitted_at AT TIME ZONE 'Asia/Bangkok')::date > t.due_date) AS late_count,
		COUNT(a.uuid) FILTER (WHERE s.uuid IS NULL AND t.due_date >= ?) AS pending_count,
		COUNT(a.uuid) FILTER (WHERE s.uuid IS NULL AND t.due_date < ?) AS overdue_count`, today, today).
		Joins("JOIN academic_years AS y ON y.uuid = t.academic_year_uuid").
		Joins("LEFT JOIN topic_assignees AS a ON a.topic_uuid = t.uuid").
		Joins("LEFT JOIN submissions AS s ON s.topic_uuid = a.topic_uuid AND s.user_uuid = a.user_uuid").
		Where("y.year BETWEEN ? AND ?", minYear, maxYear).
		Group("y.year, t.semester, t.division_uuid").Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("aggregate executive report: %w", err)
	}
	return rows, nil
}

func buildReport(period, previous Period, trendPeriods []Period, divisions []model.Division, rows []aggregate, now time.Time) Report {
	result := Report{Period: period, PreviousPeriod: previous, GeneratedAt: now,
		Divisions: make([]DivisionComparison, 0, len(divisions)), Trend: make([]TrendPeriod, 0, len(trendPeriods))}
	var currentSchool, previousSchool Metrics
	for _, division := range divisions {
		current := periodMetrics(rows, period, division.ID)
		prior := periodMetrics(rows, previous, division.ID)
		result.Divisions = append(result.Divisions, DivisionComparison{Division: publicDivision(division), Comparison: compare(current, prior)})
		addMetrics(&currentSchool, current)
		addMetrics(&previousSchool, prior)
	}
	result.School = compare(withRates(currentSchool), withRates(previousSchool))
	for _, period := range trendPeriods {
		point := TrendPeriod{Year: period.Year, Semester: *period.Semester, Divisions: make([]DivisionMetrics, 0, len(divisions))}
		for _, division := range divisions {
			metrics := periodMetrics(rows, period, division.ID)
			point.Divisions = append(point.Divisions, DivisionMetrics{Division: publicDivision(division), Metrics: metrics})
			addMetrics(&point.School, metrics)
		}
		point.School = withRates(point.School)
		result.Trend = append(result.Trend, point)
	}
	return result
}

func publicDivision(division model.Division) Division {
	return Division{ID: division.ID, Code: division.Code, Name: division.Name, ShortName: division.ShortName}
}

func periodMetrics(rows []aggregate, period Period, division uuid.UUID) Metrics {
	var result Metrics
	for _, row := range rows {
		if row.Year == period.Year && row.DivisionID == division && (period.Semester == nil || row.Semester == *period.Semester) {
			addMetrics(&result, row.Metrics)
		}
	}
	return withRates(result)
}

func addMetrics(total *Metrics, value Metrics) {
	total.TopicCount += value.TopicCount
	total.RequiredCount += value.RequiredCount
	total.SubmittedCount += value.SubmittedCount
	total.OnTimeCount += value.OnTimeCount
	total.LateCount += value.LateCount
	total.PendingCount += value.PendingCount
	total.OverdueCount += value.OverdueCount
}

func withRates(metrics Metrics) Metrics {
	if metrics.RequiredCount > 0 {
		submitted := round(100 * float64(metrics.SubmittedCount) / float64(metrics.RequiredCount))
		onTime := round(100 * float64(metrics.OnTimeCount) / float64(metrics.RequiredCount))
		metrics.SubmissionRate, metrics.OnTimeRate = &submitted, &onTime
	}
	return metrics
}

func compare(current, previous Metrics) Comparison {
	result := Comparison{Current: current, Previous: previous}
	if current.SubmissionRate != nil && previous.SubmissionRate != nil {
		change := round(*current.SubmissionRate - *previous.SubmissionRate)
		result.SubmissionRateChange = &change
	}
	return result
}

func round(value float64) float64 { return math.Round(value*100) / 100 }
