package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/FhLk/SDMS-Backend/internal/admin"
	"github.com/FhLk/SDMS-Backend/internal/auth"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/testutil"
	"github.com/google/uuid"
)

type fakeAdminInsights struct {
	overview func(context.Context) (admin.Overview, error)
	logs     func(context.Context, admin.AuditFilter) (admin.AuditPage, error)
}

func (f fakeAdminInsights) Overview(ctx context.Context) (admin.Overview, error) {
	return f.overview(ctx)
}
func (f fakeAdminInsights) ListAuditLogs(ctx context.Context, filter admin.AuditFilter) (admin.AuditPage, error) {
	return f.logs(ctx, filter)
}

func TestAdminInsightsAuthorizationAndFilters(t *testing.T) {
	actorID, targetID, cursor := uuid.New(), uuid.New(), uuid.New()
	app := New(Dependencies{
		Auth: fakeAuthService{currentUser: func(_ context.Context, token string) (auth.Profile, error) {
			if token == "" {
				return auth.Profile{}, auth.ErrUnauthenticated
			}
			return auth.Profile{User: model.User{IDModel: model.IDModel{ID: actorID}, IsAdmin: token == "admin-session", IsExec: token == "exec-session"}}, nil
		}}, AuthConfig: testAuthConfig(),
		AdminInsights: fakeAdminInsights{
			overview: func(context.Context) (admin.Overview, error) { return admin.Overview{}, nil },
			logs: func(_ context.Context, filter admin.AuditFilter) (admin.AuditPage, error) {
				if filter.Limit != 3 || filter.Action != "user.updated" || filter.ActorID == nil || *filter.ActorID != actorID || filter.TargetID == nil || *filter.TargetID != targetID || filter.Before == nil || *filter.Before != cursor {
					t.Fatalf("unexpected filters: %+v", filter)
				}
				return admin.AuditPage{Items: []model.AuditLog{}}, nil
			},
		},
	})
	for _, path := range []string{"/api/admin/overview", "/api/admin/audit-logs"} {
		for _, token := range []string{"", "teacher-session", "exec-session"} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			if token != "" {
				req.AddCookie(&http.Cookie{Name: "sdms_session", Value: token})
			}
			res, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			want := http.StatusForbidden
			if token == "" {
				want = http.StatusUnauthorized
			}
			if res.StatusCode != want {
				t.Fatalf("%s as %q: %d", path, token, res.StatusCode)
			}
		}
	}
	for _, path := range []string{"/api/admin/overview", "/api/admin/audit-logs?limit=3&action=user.updated&actor_id=" + actorID.String() + "&target_id=" + targetID.String() + "&before=" + cursor.String()} {
		res, err := app.Test(adminRequest(http.MethodGet, path, ""))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("admin %s: %d", path, res.StatusCode)
		}
	}
	for _, query := range []string{"limit=0", "limit=101", "limit=abc", "actor_id=bad", "target_id=bad", "before=00000000-0000-0000-0000-000000000000"} {
		res, err := app.Test(adminRequest(http.MethodGet, "/api/admin/audit-logs?"+query, ""))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s: %d", query, res.StatusCode)
		}
	}
}

func TestAdminHTTPFlowWithPostgreSQL(t *testing.T) {
	db := testutil.PostgreSQL(t)
	users := admin.NewUserService(db)
	owner, err := users.CreateUser(testutil.MainContext(), admin.CreateUserInput{Username: "admin", FirstName: "Verified Admin", Password: "admin-password", IsAdmin: true})
	if err != nil {
		t.Fatal(err)
	}
	app := New(Dependencies{Auth: testAuthService(t, db), AuthConfig: testAuthConfig(), UserAdmin: users, AdminInsights: admin.NewInsightsService(db)})
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"admin","password":"admin-password"}`))
	req.Header.Set("Content-Type", "application/json")
	login, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	login.Body.Close()
	if login.StatusCode != http.StatusOK || len(login.Cookies()) == 0 {
		t.Fatalf("login: %d", login.StatusCode)
	}
	cookie := login.Cookies()[0]
	if cookie.Name != testAuthConfig().CookieName || !cookie.HttpOnly || strings.Count(cookie.Value, ".") != 2 {
		t.Fatal("expected a JWT in the HttpOnly session cookie")
	}
	call := func(method, path, body string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(cookie)
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		payload, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, payload)
		}
		return payload
	}
	call(http.MethodPatch, "/api/admin/users/"+owner.ID.String(), `{"is_admin":false}`, http.StatusConflict)
	call(http.MethodPatch, "/api/admin/users/"+owner.ID.String(), `{"is_active":false}`, http.StatusConflict)
	body := call(http.MethodPost, "/api/admin/users", `{"username":"teacher","first_name":"Teacher","password":"initial-secret","actor_id":"00000000-0000-0000-0000-000000000001"}`, http.StatusOK)
	var created struct {
		Data struct {
			ID uuid.UUID `json:"user_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatal(err)
	}
	call(http.MethodPost, "/api/admin/users/"+created.Data.ID.String()+"/password", `{"password":"replacement-secret"}`, http.StatusOK)
	body = call(http.MethodGet, "/api/admin/audit-logs?actor_id="+owner.ID.String(), "", http.StatusOK)
	var logs struct {
		Data admin.AuditPage `json:"data"`
	}
	if err := json.Unmarshal(body, &logs); err != nil {
		t.Fatal(err)
	}
	if len(logs.Data.Items) != 2 {
		t.Fatalf("HTTP audit events: %s", body)
	}
	for _, event := range logs.Data.Items {
		if event.ActorID == nil || *event.ActorID != owner.ID || event.ActorName != "Verified Admin" {
			t.Fatal("actor not derived from authenticated session")
		}
	}
	if strings.Contains(string(body), "secret") || strings.Contains(string(body), "password_hash") {
		t.Fatal("password in audit response")
	}
	call(http.MethodGet, "/api/admin/overview", "", http.StatusOK)

	// The same signed cookie must reflect a role change on the next request.
	if err := db.Model(&model.User{}).Where("uuid = ?", owner.ID).Update("is_admin", false).Error; err != nil {
		t.Fatal(err)
	}
	call(http.MethodGet, "/api/admin/overview", "", http.StatusForbidden)
	call(http.MethodGet, "/api/me", "", http.StatusOK)
	original := cookie.Value
	cookie.Value += "x"
	call(http.MethodGet, "/api/me", "", http.StatusUnauthorized)
	cookie.Value = original
	call(http.MethodPost, "/api/auth/logout", "", http.StatusOK)
	call(http.MethodGet, "/api/me", "", http.StatusUnauthorized)
	call(http.MethodPost, "/api/auth/logout", "", http.StatusOK)
}
