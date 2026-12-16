package server

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/FhLk/SDMS-Backend/internal/apperror"
	"github.com/FhLk/SDMS-Backend/internal/notification"
	"github.com/FhLk/SDMS-Backend/internal/submission"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"strconv"
)

type draftService interface {
	GetDraft(context.Context, uuid.UUID, uuid.UUID) (*submission.Draft, error)
	SaveDraft(context.Context, submission.DraftInput) (*submission.Draft, error)
	DeleteDraft(context.Context, uuid.UUID, uuid.UUID) error
}
type notificationService interface {
	List(context.Context, uuid.UUID, notification.Filter) (notification.Page, error)
	Read(context.Context, uuid.UUID, uuid.UUID) error
}
type teacherHandler struct {
	drafts        draftService
	notifications notificationService
}

func (h teacherHandler) draft(c fiber.Ctx) error {
	if h.drafts == nil {
		return apperror.New(503, "SERVICE_UNAVAILABLE", "Draft service unavailable")
	}
	profile, _ := authenticatedProfile(c)
	id, err := parseTopicUUID(c)
	if err != nil {
		return err
	}
	var draft *submission.Draft
	switch c.Method() {
	case fiber.MethodGet:
		draft, err = h.drafts.GetDraft(c.Context(), id, profile.User.UUID)
	case fiber.MethodDelete:
		err = h.drafts.DeleteDraft(c.Context(), id, profile.User.UUID)
	case fiber.MethodPut:
		if len(c.Body()) > 1024*1024 {
			return apperror.New(400, "INVALID_REQUEST", "Draft must not exceed 1 MiB")
		}
		var request struct {
			Values   map[string]json.RawMessage `json:"values"`
			Revision *int64                     `json:"revision"`
		}
		if json.Unmarshal(c.Body(), &request) != nil || request.Revision == nil {
			return apperror.New(400, "INVALID_REQUEST", "values and revision are required")
		}
		draft, err = h.drafts.SaveDraft(c.Context(), submission.DraftInput{UpsertInput: submission.UpsertInput{TopicUUID: id, UserUUID: profile.User.UUID, Values: request.Values}, Revision: *request.Revision})
	}
	if errors.Is(err, submission.ErrDraftConflict) {
		return apperror.New(409, "DRAFT_CONFLICT", "Reload the latest draft before saving")
	}
	if err != nil {
		return mapSubmissionError(err)
	}
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	if c.Method() == fiber.MethodDelete {
		return ResponseSuccess(c, nil)
	}
	return ResponseSuccess(c, fiber.Map{"draft": draft})
}
func (h teacherHandler) listNotifications(c fiber.Ctx) error {
	if h.notifications == nil {
		return apperror.New(503, "SERVICE_UNAVAILABLE", "Notification service unavailable")
	}
	profile, _ := authenticatedProfile(c)
	filter := notification.Filter{Limit: 20}
	if value := c.Query("limit"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 100 {
			return apperror.New(400, "INVALID_QUERY", "limit must be 1-100")
		}
		filter.Limit = n
	}
	if value := c.Query("before"); value != "" {
		id, err := uuid.Parse(value)
		if err != nil || id == uuid.Nil {
			return apperror.New(400, "INVALID_QUERY", "before must be a non-zero UUID")
		}
		filter.Before = &id
	}
	if value := c.Query("unread_only"); value != "" {
		v, err := strconv.ParseBool(value)
		if err != nil {
			return apperror.New(400, "INVALID_QUERY", "unread_only must be boolean")
		}
		filter.UnreadOnly = v
	}
	result, err := h.notifications.List(c.Context(), profile.User.UUID, filter)
	if err != nil {
		return apperror.Wrap(500, "INTERNAL_SERVER_ERROR", "Internal server error", err)
	}
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	return ResponseSuccess(c, result)
}
func (h teacherHandler) readNotification(c fiber.Ctx) error {
	if h.notifications == nil {
		return apperror.New(503, "SERVICE_UNAVAILABLE", "Notification service unavailable")
	}
	profile, _ := authenticatedProfile(c)
	id, err := uuid.Parse(c.Params("uuid"))
	if err != nil || id == uuid.Nil {
		return apperror.New(400, "INVALID_QUERY", "Invalid notification UUID")
	}
	err = h.notifications.Read(c.Context(), profile.User.UUID, id)
	if errors.Is(err, notification.ErrNotFound) {
		return apperror.New(404, "NOTIFICATION_NOT_FOUND", "Notification not found")
	}
	if err != nil {
		return apperror.Wrap(500, "INTERNAL_SERVER_ERROR", "Internal server error", err)
	}
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	return ResponseSuccess(c, nil)
}
