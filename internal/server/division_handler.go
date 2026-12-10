package server

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/apperror"
	"github.com/FhLk/SDMS-Backend/internal/auth"
	"github.com/FhLk/SDMS-Backend/internal/division"
	"github.com/FhLk/SDMS-Backend/internal/executive"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type divisionMonitoringService interface {
	Dashboard(context.Context, auth.Profile, string, division.DashboardFilter) (division.Dashboard, error)
	AuditLogs(context.Context, auth.Profile, string, division.AuditFilter) (division.AuditPage, error)
}

type divisionReportService interface {
	ReportForDivision(context.Context, auth.Profile, string, executive.Filter) (executive.Report, error)
}

type divisionHandler struct {
	monitoring divisionMonitoringService
	reports    divisionReportService
}

func parseDivisionPage(c fiber.Ctx) (division.PageFilter, error) {
	filter := division.PageFilter{Limit: 20}
	if value := c.Query("limit"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 100 {
			return filter, mapDivisionError(division.ErrInvalidFilter)
		}
		filter.Limit = n
	}
	if value := c.Query("before"); value != "" {
		id, err := uuid.Parse(value)
		if err != nil || id == uuid.Nil {
			return filter, mapDivisionError(division.ErrInvalidFilter)
		}
		filter.Before = &id
	}
	return filter, nil
}

func (h divisionHandler) dashboard(c fiber.Ctx) error {
	if h.monitoring == nil {
		return apperror.New(503, "SERVICE_UNAVAILABLE", "Division monitoring unavailable")
	}
	profile, _ := authenticatedProfile(c)
	period, err := parseExecutiveFilter(c)
	if err != nil {
		return err
	}
	page, err := parseDivisionPage(c)
	if err != nil {
		return err
	}
	filter := division.DashboardFilter{Filter: period, PageFilter: page, Status: c.Query("status"), NearDueDays: 7}
	if value := c.Query("near_due_days"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 30 {
			return mapDivisionError(division.ErrInvalidFilter)
		}
		filter.NearDueDays = n
	}
	result, err := h.monitoring.Dashboard(c.Context(), profile, c.Params("code"), filter)
	if err != nil {
		return mapDivisionError(err)
	}
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	return ResponseSuccess(c, result)
}

func (h divisionHandler) auditLogs(c fiber.Ctx) error {
	if h.monitoring == nil {
		return apperror.New(503, "SERVICE_UNAVAILABLE", "Division monitoring unavailable")
	}
	profile, _ := authenticatedProfile(c)
	page, err := parseDivisionPage(c)
	if err != nil {
		return err
	}
	filter := division.AuditFilter{PageFilter: page, Action: c.Query("action")}
	if value := c.Query("topic_uuid"); value != "" {
		id, err := uuid.Parse(value)
		if err != nil || id == uuid.Nil {
			return mapDivisionError(division.ErrInvalidFilter)
		}
		filter.TopicUUID = &id
	}
	result, err := h.monitoring.AuditLogs(c.Context(), profile, c.Params("code"), filter)
	if err != nil {
		return mapDivisionError(err)
	}
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	return ResponseSuccess(c, result)
}

func (h divisionHandler) getReport(c fiber.Ctx) (executive.Report, error) {
	if h.reports == nil {
		return executive.Report{}, apperror.New(503, "SERVICE_UNAVAILABLE", "Division reporting unavailable")
	}
	profile, _ := authenticatedProfile(c)
	filter, err := parseExecutiveFilter(c)
	if err != nil {
		return executive.Report{}, err
	}
	result, err := h.reports.ReportForDivision(c.Context(), profile, c.Params("code"), filter)
	if err != nil {
		return executive.Report{}, mapDivisionError(err)
	}
	return result, nil
}

// The division API has no school aggregates or comparisons with other divisions.
type divisionTrend struct {
	Year     int16             `json:"year"`
	Semester int16             `json:"semester"`
	Metrics  executive.Metrics `json:"metrics"`
}
type divisionReport struct {
	Division       *executive.Division `json:"division"`
	Period         executive.Period    `json:"period"`
	PreviousPeriod executive.Period    `json:"previous_period"`
	GeneratedAt    time.Time           `json:"generated_at"`
	executive.Comparison
	Trend []divisionTrend `json:"trend"`
}

func (h divisionHandler) report(c fiber.Ctx) error {
	report, err := h.getReport(c)
	if err != nil {
		return err
	}
	result := divisionReport{Division: report.ScopeDivision, Period: report.Period, PreviousPeriod: report.PreviousPeriod,
		GeneratedAt: report.GeneratedAt, Comparison: report.School, Trend: make([]divisionTrend, 0, len(report.Trend))}
	for _, point := range report.Trend {
		result.Trend = append(result.Trend, divisionTrend{point.Year, point.Semester, point.School})
	}
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	return ResponseSuccess(c, result)
}

func (h divisionHandler) export(c fiber.Ctx) error {
	format := c.Query("format")
	if format != "xlsx" && format != "pdf" {
		return apperror.New(400, "INVALID_EXPORT_FORMAT", "format must be xlsx or pdf")
	}
	report, err := h.getReport(c)
	if err != nil {
		return err
	}
	var content []byte
	contentType := "application/pdf"
	if format == "xlsx" {
		content, err = executive.ExportXLSX(report)
		contentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	} else {
		content, err = executive.ExportPDF(report)
	}
	if err != nil {
		return mapDivisionError(err)
	}
	semester := "all"
	if report.Period.Semester != nil {
		semester = strconv.Itoa(int(*report.Period.Semester))
	}
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	c.Set(fiber.HeaderContentType, contentType)
	c.Set("X-Content-Type-Options", "nosniff")
	c.Attachment(fmt.Sprintf("sdms-division-%s-%d-semester-%s.%s", report.ScopeDivision.UUID, report.Period.Year, semester, format))
	return c.Send(content)
}

func mapDivisionError(err error) error {
	switch {
	case errors.Is(err, division.ErrForbidden):
		return apperror.New(403, "FORBIDDEN", "Division head or executive role required for this division")
	case errors.Is(err, division.ErrNotFound):
		return apperror.New(404, "DIVISION_NOT_FOUND", "Division not found")
	case errors.Is(err, division.ErrInvalidFilter):
		return apperror.New(400, "INVALID_DIVISION_FILTER", "Invalid status, action, UUID, limit (1-100), or near_due_days (1-30)")
	default:
		return mapExecutiveError(err)
	}
}
