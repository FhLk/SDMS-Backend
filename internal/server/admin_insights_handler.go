package server

import (
	"context"
	"strconv"

	"github.com/FhLk/SDMS-Backend/internal/admin"
	"github.com/FhLk/SDMS-Backend/internal/apperror"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type adminInsightsService interface {
	Overview(context.Context) (admin.Overview, error)
	ListAuditLogs(context.Context, admin.AuditFilter) (admin.AuditPage, error)
}

type adminInsightsHandler struct{ service adminInsightsService }

func (h adminInsightsHandler) overview(c fiber.Ctx) error {
	if h.service == nil {
		return apperror.New(fiber.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "Administration insights service unavailable")
	}
	result, err := h.service.Overview(c.Context())
	if err != nil {
		return mapAdminUserError(err)
	}
	return ResponseSuccess(c, result)
}

func (h adminInsightsHandler) auditLogs(c fiber.Ctx) error {
	if h.service == nil {
		return apperror.New(fiber.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "Administration insights service unavailable")
	}
	filter := admin.AuditFilter{Action: c.Query("action"), Limit: 50}
	if value := c.Query("limit"); value != "" {
		limit, err := strconv.Atoi(value)
		if err != nil || limit < 1 || limit > 100 {
			return mapAdminUserError(&admin.ValidationError{Field: "limit", Message: "limit must be between 1 and 100"})
		}
		filter.Limit = limit
	}
	for _, field := range []struct {
		name   string
		target **uuid.UUID
	}{
		{"actor_uuid", &filter.ActorUUID}, {"target_uuid", &filter.TargetUUID}, {"before", &filter.Before},
	} {
		if value := c.Query(field.name); value != "" {
			parsed, err := uuid.Parse(value)
			if err != nil || parsed == uuid.Nil {
				return mapAdminUserError(&admin.ValidationError{Field: field.name, Message: field.name + " must be a valid non-zero UUID"})
			}
			*field.target = &parsed
		}
	}
	result, err := h.service.ListAuditLogs(c.Context(), filter)
	if err != nil {
		return mapAdminUserError(err)
	}
	return ResponseSuccess(c, result)
}
