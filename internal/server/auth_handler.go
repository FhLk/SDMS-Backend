package server

import (
	"context"
	"errors"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/apperror"
	"github.com/FhLk/SDMS-Backend/internal/auth"
	"github.com/FhLk/SDMS-Backend/internal/config"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/limiter"
	"github.com/google/uuid"
)

type authService interface {
	Login(context.Context, auth.LoginInput) (auth.LoginResult, error)
	Logout(context.Context, string) error
	CurrentUser(context.Context, string) (auth.Profile, error)
}

// Dependencies contains services required by HTTP handlers.
type Dependencies struct {
	Auth               authService
	AccountSelf        accountSelfService
	Avatars            avatarService
	Drafts             draftService
	Notifications      notificationService
	AuthConfig         config.AuthConfig
	UserAdmin          adminUserService
	OrganizationAdmin  adminOrganizationService
	AdminInsights      adminInsightsService
	ExecutiveReports   executiveReportService
	DivisionReports    divisionReportService
	DivisionMonitoring divisionMonitoringService
	Topics             topicService
	Uploads            uploadService
	Submissions        submissionService
	Home               homeService
	Portfolio          portfolioService
	Search             searchService
}

type authHandler struct {
	service authService
	config  config.AuthConfig
}

type loginRequest struct {
	Username string `json:"username" form:"username"`
	Password string `json:"password" form:"password"`
}

type messageResponse struct {
	Message string `json:"message"`
}

type divisionResponse struct {
	ID        uuid.UUID `json:"division_id"`
	Code      string    `json:"code"`
	Name      string    `json:"name"`
	ShortName string    `json:"short_name"`
}

type meResponse struct {
	ID            uuid.UUID          `json:"user_id"`
	Username      string             `json:"username"`
	Prefix        string             `json:"prefix"`
	FirstName     string             `json:"first_name"`
	LastName      string             `json:"last_name"`
	FullName      string             `json:"full_name"`
	AvatarURL     *string            `json:"avatar_url"`
	Role          string             `json:"role"`
	IsExec        bool               `json:"is_exec"`
	IsAdmin       bool               `json:"is_admin"`
	Divisions     []divisionResponse `json:"divisions"`
	HeadDivisions []divisionResponse `json:"head_divisions"`
}

func (h authHandler) loginIP(c fiber.Ctx) string {
	if h.config.TrustWorkerIP {
		ip, err := netip.ParseAddr(c.Get("X-SDMS-Client-IP"))
		if err == nil && ip.Zone() == "" {
			return ip.Unmap().String()
		}
	}
	return c.IP()
}

// A school may share one public IP. Successful logins return their slot.
func (h authHandler) loginIPLimiter() fiber.Handler {
	return limiter.New(limiter.Config{
		Max:                    30,
		Expiration:             time.Minute,
		KeyGenerator:           h.loginIP,
		SkipSuccessfulRequests: true,
		LimitReached: func(c fiber.Ctx) error {
			// Fiber has already set Retry-After for the current IP window.
			return loginThrottled(c, "ip")
		},
	})
}

func loginThrottled(c fiber.Ctx, scope string) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	c.Set("X-RateLimit-Scope", scope)
	return ResponseError(c, fiber.StatusTooManyRequests, "Too many login attempts")
}

// login validates the request, delegates credential checks to the auth service,
// and returns the signed session JWT only through a protected browser cookie.
func (h authHandler) login(c fiber.Ctx) error {
	if h.service == nil {
		return apperror.New(fiber.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "Authentication service unavailable")
	}

	var request loginRequest
	if err := c.Bind().Body(&request); err != nil {
		return ResponseError(c, fiber.StatusBadRequest, "Invalid request body")
	}
	if strings.TrimSpace(request.Username) == "" || request.Password == "" {
		return ResponseError(c, fiber.StatusBadRequest, "Username and password are required")
	}

	result, err := h.service.Login(c.Context(), auth.LoginInput{
		Username:  request.Username,
		Password:  request.Password,
		IP:        h.loginIP(c),
		UserAgent: c.Get(fiber.HeaderUserAgent),
	})
	if err != nil {
		var limited *auth.LoginLimited
		if errors.As(err, &limited) {
			seconds := max(1, int((limited.RetryAfter+time.Second-1)/time.Second))
			c.Set(fiber.HeaderRetryAfter, strconv.Itoa(seconds))
			return loginThrottled(c, "username")
		}
		// Set the response status before the IP limiter accounts for this attempt.
		return handleError(c, mapAuthError(err))
	}

	h.setSessionCookie(c, result.Token, result.ExpiresAt)
	return ResponseSuccess(c, nil)
}

// logout revokes the server-side session and expires its matching browser cookie.
func (h authHandler) logout(c fiber.Ctx) error {
	if h.service == nil {
		return apperror.New(fiber.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "Authentication service unavailable")
	}

	token := c.Cookies(h.config.CookieName)
	// Clear the browser cookie even if revoking the database session later fails.
	h.clearSessionCookie(c)
	if err := h.service.Logout(c.Context(), token); err != nil {
		return mapAuthError(err)
	}
	return ResponseSuccess(c, nil)
}

// me นำ profile ที่ middleware ตรวจสอบแล้วมาสร้าง response โดยไม่ query ซ้ำ.
func (h authHandler) me(c fiber.Ctx) error {
	profile, ok := authenticatedProfile(c)
	if !ok {
		return apperror.New(fiber.StatusUnauthorized, "UNAUTHORIZED", "Authentication required")
	}
	return ResponseSuccess(c, newMeResponse(profile))
}

// setSessionCookie keeps the token inaccessible to JavaScript and limits normal
// cross-site sending with SameSite=Lax. Secure is enabled through configuration.
func (h authHandler) setSessionCookie(c fiber.Ctx, token string, expiresAt time.Time) {
	c.Cookie(&fiber.Cookie{
		Name:     h.config.CookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(h.config.SessionTTL / time.Second),
		Expires:  expiresAt,
		Secure:   h.config.CookieSecure,
		HTTPOnly: true,
		SameSite: fiber.CookieSameSiteLaxMode,
	})
}

// clearSessionCookie repeats the original cookie scope so browsers remove the
// same cookie instead of creating an expired cookie under a different scope.
func (h authHandler) clearSessionCookie(c fiber.Ctx) {
	c.Cookie(&fiber.Cookie{
		Name:     h.config.CookieName,
		Path:     "/",
		MaxAge:   -1,
		Expires:  time.Unix(1, 0).UTC(),
		Secure:   h.config.CookieSecure,
		HTTPOnly: true,
		SameSite: fiber.CookieSameSiteLaxMode,
	})
}

// mapAuthError exposes stable, non-sensitive API errors while retaining a
// generic response for unexpected database or infrastructure failures.
func mapAuthError(err error) error {
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials):
		return apperror.New(fiber.StatusUnauthorized, "INVALID_CREDENTIALS", "Invalid username or password")
	case errors.Is(err, auth.ErrUnauthenticated):
		return apperror.New(fiber.StatusUnauthorized, "UNAUTHORIZED", "Authentication required")
	default:
		return apperror.Wrap(fiber.StatusInternalServerError, "INTERNAL_SERVER_ERROR", "Internal server error", err)
	}
}

func newMeResponse(profile auth.Profile) meResponse {
	return meResponse{
		ID:            profile.User.ID,
		Username:      profile.User.Username,
		Prefix:        profile.User.Prefix,
		FirstName:     profile.User.FirstName,
		LastName:      profile.User.LastName,
		FullName:      profile.User.DisplayName(),
		AvatarURL:     avatarURL("/api/me/avatar", profile.User.AvatarKey),
		Role:          primaryRole(profile),
		IsExec:        profile.User.IsExec,
		IsAdmin:       profile.User.IsAdmin,
		Divisions:     divisionResponses(profile.Divisions),
		HeadDivisions: divisionResponses(profile.HeadDivisions),
	}
}

func primaryRole(profile auth.Profile) string {
	// A user may satisfy several role rules. Use the most privileged role as the
	// primary label while still returning headed divisions separately.
	switch {
	case profile.User.IsAdmin:
		return "admin"
	case profile.User.IsExec:
		return "executive"
	case len(profile.HeadDivisions) > 0:
		return "division_head"
	default:
		return "teacher"
	}
}

func divisionResponses(divisions []model.Division) []divisionResponse {
	responses := make([]divisionResponse, 0, len(divisions))
	for _, division := range divisions {
		responses = append(responses, divisionResponse{
			ID:        division.ID,
			Code:      division.Code,
			Name:      division.Name,
			ShortName: division.ShortName,
		})
	}
	return responses
}
