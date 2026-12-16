package server

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"

	"github.com/FhLk/SDMS-Backend/internal/apperror"
	"github.com/FhLk/SDMS-Backend/internal/auth"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/upload"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type avatarService interface {
	Upload(context.Context, string, io.Reader) (auth.Profile, error)
	Delete(context.Context, string) (auth.Profile, error)
	Open(context.Context, auth.Profile, uuid.UUID) (io.ReadCloser, error)
}

type avatarHandler struct {
	service    avatarService
	cookieName string
}

func userAvatarURL(user model.User) *string {
	return avatarURL("/api/users/"+user.ID.String()+"/avatar", user.AvatarKey)
}

func avatarURL(path, key string) *string {
	if key == "" {
		return nil
	}
	// Change the image source on replacement without exposing a storage key.
	version := sha256.Sum256([]byte(key))
	url := fmt.Sprintf("%s?v=%x", path, version[:8])
	return &url
}

func (h avatarHandler) update(c fiber.Ctx) error {
	if h.service == nil {
		return apperror.New(503, "SERVICE_UNAVAILABLE", "Avatar service unavailable")
	}
	token := c.Cookies(h.cookieName)
	var profile auth.Profile
	var err error
	if c.Method() == fiber.MethodDelete {
		profile, err = h.service.Delete(c.Context(), token)
	} else {
		form, parseErr := c.MultipartForm()
		if parseErr != nil || len(form.Value) != 0 || len(form.File) != 1 || len(form.File["file"]) != 1 {
			return apperror.New(400, "INVALID_REQUEST", "Provide exactly one image in the file field")
		}
		header := form.File["file"][0]
		if header.Size > upload.MaxAvatarSize {
			return apperror.New(413, "FILE_TOO_LARGE", upload.ErrAvatarTooLarge.Error())
		}
		file, openErr := header.Open()
		if openErr != nil {
			return apperror.Wrap(400, "INVALID_FILE", "Uploaded file cannot be read", openErr)
		}
		defer file.Close()
		profile, err = h.service.Upload(c.Context(), token, file)
	}
	switch {
	case errors.Is(err, upload.ErrAvatarTooLarge):
		return apperror.New(413, "FILE_TOO_LARGE", upload.ErrAvatarTooLarge.Error())
	case errors.Is(err, upload.ErrInvalidAvatar):
		return apperror.New(400, "INVALID_FILE", upload.ErrInvalidAvatar.Error())
	case err != nil:
		return mapAuthError(err)
	}
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	return ResponseSuccess(c, newMeResponse(profile))
}

func (h avatarHandler) get(c fiber.Ctx) error {
	if h.service == nil {
		return apperror.New(503, "SERVICE_UNAVAILABLE", "Avatar service unavailable")
	}
	profile, ok := authenticatedProfile(c)
	if !ok {
		return mapAuthError(auth.ErrUnauthenticated)
	}
	userID := profile.User.ID
	if c.Params("user_id") != "" {
		id, err := parseUserID(c)
		if err != nil {
			return err
		}
		userID = id
	}
	content, err := h.service.Open(c.Context(), profile, userID)
	if err != nil {
		return mapFileDownloadError(err)
	}
	c.Set(fiber.HeaderContentType, "image/png")
	c.Set(fiber.HeaderContentDisposition, "inline")
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	c.Set("X-Content-Type-Options", "nosniff")
	if err := c.SendStream(content); err != nil {
		_ = content.Close()
		return err
	}
	return nil
}
