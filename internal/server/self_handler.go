package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/FhLk/SDMS-Backend/internal/apperror"
	"github.com/FhLk/SDMS-Backend/internal/auth"
	"github.com/gofiber/fiber/v3"
	"io"
)

type accountSelfService interface {
	UpdateProfile(context.Context, string, auth.UpdateProfileInput) (auth.Profile, error)
	ChangePassword(context.Context, string, auth.ChangePasswordInput) error
}
type selfHandler struct {
	service accountSelfService
	auth    authHandler
}

// Accept only declared properties, never target identifiers or role flags.
func decodeSelfBody(c fiber.Ctx, target any) error {
	if len(c.Body()) > 4096 {
		return apperror.New(400, "INVALID_REQUEST", "Request body must not exceed 4096 bytes")
	}
	decoder := json.NewDecoder(bytes.NewReader(c.Body()))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return apperror.New(400, "INVALID_REQUEST", "Invalid JSON or unsupported properties")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return apperror.New(400, "INVALID_REQUEST", "Request must contain one JSON object")
	}
	return nil
}
func mapSelfError(err error) error {
	var invalid *auth.ValidationError
	if errors.As(err, &invalid) {
		return apperror.New(400, "VALIDATION_ERROR", invalid.Message)
	}
	if errors.Is(err, auth.ErrWrongPassword) {
		return apperror.New(400, "INVALID_CURRENT_PASSWORD", "Current password is incorrect")
	}
	return mapAuthError(err)
}
func (h selfHandler) update(c fiber.Ctx) error {
	if h.service == nil {
		return apperror.New(503, "SERVICE_UNAVAILABLE", "Account service unavailable")
	}
	var input auth.UpdateProfileInput
	if err := decodeSelfBody(c, &input); err != nil {
		return err
	}
	profile, err := h.service.UpdateProfile(c.Context(), c.Cookies(h.auth.config.CookieName), input)
	if err != nil {
		return mapSelfError(err)
	}
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	return ResponseSuccess(c, newMeResponse(profile))
}
func (h selfHandler) password(c fiber.Ctx) error {
	if h.service == nil {
		return apperror.New(503, "SERVICE_UNAVAILABLE", "Account service unavailable")
	}
	var input auth.ChangePasswordInput
	if err := decodeSelfBody(c, &input); err != nil {
		return err
	}
	if err := h.service.ChangePassword(c.Context(), c.Cookies(h.auth.config.CookieName), input); err != nil {
		return mapSelfError(err)
	}
	h.auth.clearSessionCookie(c)
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	return ResponseSuccess(c, nil)
}
