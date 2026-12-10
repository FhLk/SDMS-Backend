package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/admin"
	"github.com/FhLk/SDMS-Backend/internal/auth"
	"github.com/FhLk/SDMS-Backend/internal/division"
	"github.com/FhLk/SDMS-Backend/internal/executive"
	"github.com/FhLk/SDMS-Backend/internal/home"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/testutil"
	"github.com/google/uuid"
	"github.com/xuri/excelize/v2"
)

func TestDivisionRoutesAndRoleRevocationWithPostgreSQL(t *testing.T) {
	db := testutil.PostgreSQL(t)
	ctx := context.Background()
	user, err := admin.NewUserService(db).CreateUser(ctx, admin.CreateUserInput{Username: "head", FirstName: "หัวหน้า", Password: "test-password", IsAdmin: true})
	if err != nil {
		t.Fatal(err)
	}
	var divisions []model.Division
	if err := db.Order("sort_order").Find(&divisions).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&divisions[0]).Update("head_user_uuid", user.UUID).Error; err != nil {
		t.Fatal(err)
	}
	authentication := auth.New(db, time.Hour)
	login, err := authentication.Login(ctx, auth.LoginInput{Username: user.Username, Password: "test-password"})
	if err != nil {
		t.Fatal(err)
	}
	app := New(Dependencies{Auth: authentication, AuthConfig: testAuthConfig(), DivisionReports: executive.NewService(db), DivisionMonitoring: division.NewService(db), Home: home.NewService(db)})
	call := func(path, token string, want int) (*http.Response, []byte) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if token != "" {
			req.AddCookie(&http.Cookie{Name: "sdms_session", Value: token})
		}
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != want {
			t.Fatalf("%s: got %d want %d: %s", path, res.StatusCode, want, body)
		}
		if want == 200 && res.Header.Get("Cache-Control") != "private, no-store" {
			t.Fatal("private response cached")
		}
		return res, body
	}
	base := "/api/divisions/" + divisions[0].Code
	other := "/api/divisions/" + divisions[1].Code
	for _, suffix := range []string{"/dashboard", "/audit-logs", "/reports", "/reports/export?format=xlsx", "/reports/export?format=pdf"} {
		call(base+suffix, "", 401)
		call(other+suffix, login.Token, 403)
	}
	_, body := call(base+"/reports", login.Token, 200)
	if bytes.Contains(body, []byte(`"school"`)) || bytes.Contains(body, []byte(divisions[1].UUID.String())) {
		t.Fatal("division report exposes school or another division")
	}
	var reportResponse struct {
		Data divisionReport `json:"data"`
	}
	if err := json.Unmarshal(body, &reportResponse); err != nil {
		t.Fatal(err)
	}
	if reportResponse.Data.Division == nil || reportResponse.Data.Division.UUID != divisions[0].UUID || len(reportResponse.Data.Trend) != 4 {
		t.Fatalf("report: %s", body)
	}
	_, body = call("/api/home", login.Token, 200)
	var homepage struct {
		Data homeResponse `json:"data"`
	}
	if err := json.Unmarshal(body, &homepage); err != nil {
		t.Fatal(err)
	}
	if homepage.Data.Overview == nil || homepage.Data.Overview.Scope != "division" || homepage.Data.Overview.School != nil || len(homepage.Data.Overview.Divisions) != 1 {
		t.Fatalf("homepage scope: %s", body)
	}
	call(base+"/dashboard", login.Token, 200)
	_, body = call(base+"/audit-logs", login.Token, 200)
	if !bytes.Contains(body, []byte(`"items":[]`)) {
		t.Fatalf("admin event leaked into division feed: %s", body)
	}
	res, body := call(base+"/reports/export?format=xlsx", login.Token, 200)
	if !strings.Contains(res.Header.Get("Content-Disposition"), ".xlsx") {
		t.Fatal("missing attachment header")
	}
	book, err := excelize.OpenReader(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	book.Close()
	res, body = call(base+"/reports/export?format=pdf", login.Token, 200)
	if !bytes.HasPrefix(body, []byte("%PDF-")) || res.Header.Get("Content-Type") != "application/pdf" {
		t.Fatal("invalid division PDF")
	}
	for _, path := range []string{"/dashboard?limit=0", "/dashboard?near_due_days=0", "/dashboard?near_due_days=31", "/dashboard?status=bad", "/dashboard?before=bad", "/dashboard?semester=3", "/audit-logs?topic_uuid=bad", "/audit-logs?action=user.updated", "/audit-logs?before=" + uuid.Nil.String(), "/reports?year=nope", "/reports/export?format=csv"} {
		call(base+path, login.Token, 400)
	}
	call(base+"/reports?year=2900", login.Token, 404)
	call(base+"/dashboard?year=2900", login.Token, 404)
	call("/api/divisions/missing/reports", login.Token, 404)

	// The same cookie loses head access immediately after reassignment.
	if err := db.Model(&divisions[0]).Update("head_user_uuid", nil).Error; err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"/dashboard", "/audit-logs", "/reports", "/reports/export?format=xlsx", "/reports/export?format=pdf"} {
		call(base+suffix, login.Token, 403)
	}
	// Executive role still grants a legitimate school-wide content scope.
	if err := db.Model(&user).Update("is_exec", true).Error; err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"/dashboard", "/audit-logs", "/reports"} {
		call(other+suffix, login.Token, 200)
	}
}
