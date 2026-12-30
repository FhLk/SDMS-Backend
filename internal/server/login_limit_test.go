package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/auth"
	"github.com/gofiber/fiber/v3"
)

func testLoginRequest(t *testing.T, app *fiber.App, username, ip string, status int, scope string) {
	t.Helper()
	req := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(fmt.Sprintf(`{"username":%q,"password":"test"}`, username)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-SDMS-Client-IP", ip)
	req.Header.Set("X-Forwarded-For", ip)
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != status {
		t.Fatalf("want %d, got %d %s", status, res.StatusCode, body)
	}
	if status == http.StatusTooManyRequests {
		seconds, err := strconv.Atoi(res.Header.Get("Retry-After"))
		if err != nil || seconds < 1 || (scope == "ip" && seconds > 60) || (scope == "username" && seconds != 2) ||
			res.Header.Get("Cache-Control") != "no-store" || res.Header.Get("X-RateLimit-Scope") != scope ||
			len(res.Cookies()) != 0 || string(body) != `{"status":429,"message":"Too many login attempts"}` {
			t.Fatalf("unexpected limit response %v %s", res.Header, body)
		}
	}
}

func TestLoginIPLimit(t *testing.T) {
	cfg := testAuthConfig()
	cfg.TrustWorkerIP = true
	calls := 0
	service := fakeAuthService{login: func(_ context.Context, in auth.LoginInput) (auth.LoginResult, error) {
		calls++
		switch in.Username {
		case "limited":
			return auth.LoginResult{}, &auth.LoginLimited{RetryAfter: 1500 * time.Millisecond}
		case "ok":
			return auth.LoginResult{Token: "ok", ExpiresAt: time.Now().Add(time.Hour)}, nil
		default:
			return auth.LoginResult{}, auth.ErrInvalidCredentials
		}
	}}
	app := New(Dependencies{Auth: service, AuthConfig: cfg})
	testLoginRequest(t, app, "limited", "192.0.2.1", 429, "username")
	for i := 0; i < 35; i++ {
		testLoginRequest(t, app, "ok", "192.0.2.2", 200, "")
	}
	for i := 0; i < 30; i++ {
		testLoginRequest(t, app, fmt.Sprintf("user%d", i), "192.0.2.2", 401, "")
	}
	before := calls
	testLoginRequest(t, app, "ok", "::ffff:192.0.2.2", 429, "ip")
	if calls != before {
		t.Fatal("blocked request reached authentication")
	}
	testLoginRequest(t, app, "ok", "192.0.2.3", 200, "")

	cfg.TrustWorkerIP = false
	app = New(Dependencies{Auth: service, AuthConfig: cfg})
	for i := 1; i <= 30; i++ {
		testLoginRequest(t, app, "incorrect", fmt.Sprintf("192.0.2.%d", i), 401, "")
	}
	testLoginRequest(t, app, "ok", "192.0.2.31", 429, "ip")
}
