package server

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/FhLk/SDMS-Backend/internal/apperror"
	"github.com/FhLk/SDMS-Backend/internal/auth"
	"github.com/FhLk/SDMS-Backend/internal/executive"
	"github.com/gofiber/fiber/v3"
)

type executiveReportService interface {
	Report(context.Context, auth.Profile, executive.Filter) (executive.Report, error)
}

type executiveHandler struct{ service executiveReportService }

func parseExecutiveFilter(c fiber.Ctx) (executive.Filter, error) {
	var filter executive.Filter
	for _, field := range []struct {
		name     string
		target   **int16
		min, max int64
	}{
		{"year", &filter.Year, 2400, 3000}, {"semester", &filter.Semester, 1, 2},
	} {
		if value := c.Query(field.name); value != "" {
			parsed, err := strconv.ParseInt(value, 10, 16)
			if err != nil || parsed < field.min || parsed > field.max {
				return filter, mapExecutiveError(executive.ErrInvalidFilter)
			}
			number := int16(parsed)
			*field.target = &number
		}
	}
	return filter, nil
}

func (h executiveHandler) getReport(c fiber.Ctx) (executive.Report, error) {
	if h.service == nil {
		return executive.Report{}, apperror.New(fiber.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "Executive reporting service unavailable")
	}
	profile, ok := authenticatedProfile(c)
	if !ok {
		return executive.Report{}, apperror.New(fiber.StatusUnauthorized, "UNAUTHORIZED", "Authentication required")
	}
	filter, err := parseExecutiveFilter(c)
	if err != nil {
		return executive.Report{}, err
	}
	report, err := h.service.Report(c.Context(), profile, filter)
	if err != nil {
		return executive.Report{}, mapExecutiveError(err)
	}
	return report, nil
}

func (h executiveHandler) report(c fiber.Ctx) error {
	report, err := h.getReport(c)
	if err != nil {
		return err
	}
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	return ResponseSuccess(c, report)
}

func (h executiveHandler) export(c fiber.Ctx) error {
	format := c.Query("format")
	if format != "xlsx" && format != "pdf" {
		return apperror.New(fiber.StatusBadRequest, "INVALID_EXPORT_FORMAT", "format must be xlsx or pdf")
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
		return mapExecutiveError(err)
	}
	semester := "all"
	if report.Period.Semester != nil {
		semester = strconv.Itoa(int(*report.Period.Semester))
	}
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	c.Set(fiber.HeaderContentType, contentType)
	c.Set("X-Content-Type-Options", "nosniff")
	c.Attachment(fmt.Sprintf("sdms-report-%d-semester-%s.%s", report.Period.Year, semester, format))
	return c.Status(fiber.StatusOK).Send(content)
}

func mapExecutiveError(err error) error {
	switch {
	case errors.Is(err, executive.ErrForbidden):
		return apperror.New(fiber.StatusForbidden, "FORBIDDEN", "Executive role required")
	case errors.Is(err, executive.ErrInvalidFilter):
		return apperror.New(fiber.StatusBadRequest, "INVALID_REPORT_FILTER", "year must be between 2400 and 3000 and semester must be 1 or 2")
	case errors.Is(err, executive.ErrYearNotFound):
		return apperror.New(fiber.StatusNotFound, "ACADEMIC_YEAR_NOT_FOUND", "Academic year not found")
	case errors.Is(err, executive.ErrNoCurrentYear):
		return apperror.New(fiber.StatusConflict, "CURRENT_YEAR_NOT_SET", "Current academic year is not set")
	default:
		return apperror.Wrap(fiber.StatusInternalServerError, "INTERNAL_SERVER_ERROR", "Internal server error", err)
	}
}
