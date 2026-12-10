package server

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/admin"
	"github.com/FhLk/SDMS-Backend/internal/auth"
	"github.com/FhLk/SDMS-Backend/internal/executive"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/testutil"
	"github.com/google/uuid"
	"github.com/xuri/excelize/v2"
)

type fakeExecutiveReports struct {
	report func(context.Context, auth.Profile, executive.Filter) (executive.Report, error)
}

func (f fakeExecutiveReports) Report(ctx context.Context, profile auth.Profile, filter executive.Filter) (executive.Report, error) {
	return f.report(ctx, profile, filter)
}

func TestExecutiveReportRoutesEnforceRolesAndFilters(t *testing.T) {
	called := 0
	app := New(Dependencies{
		Auth: fakeAuthService{currentUser: func(_ context.Context, token string) (auth.Profile, error) {
			if token == "" {
				return auth.Profile{}, auth.ErrUnauthenticated
			}
			return auth.Profile{User: model.User{UUIDModel: model.UUIDModel{UUID: uuid.New()}, IsAdmin: token == "admin" || token == "both", IsExec: token == "executive" || token == "both"}}, nil
		}}, AuthConfig: testAuthConfig(),
		ExecutiveReports: fakeExecutiveReports{report: func(_ context.Context, profile auth.Profile, filter executive.Filter) (executive.Report, error) {
			called++
			if !profile.User.IsExec {
				t.Fatal("service reached without executive role")
			}
			if filter.Year == nil || *filter.Year != 2569 || filter.Semester == nil || *filter.Semester != 1 {
				t.Fatalf("filters: %+v", filter)
			}
			return executive.Report{Period: executive.Period{Year: 2569, Semester: filter.Semester}, GeneratedAt: time.Now(), Divisions: []executive.DivisionComparison{}, Trend: []executive.TrendPeriod{}}, nil
		}},
	})
	request := func(path, token string, want int) {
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
		if res.StatusCode != want {
			body, _ := io.ReadAll(res.Body)
			t.Fatalf("%s as %s: %d %s", path, token, res.StatusCode, body)
		}
		if want == http.StatusOK && res.Header.Get("Cache-Control") != "private, no-store" {
			t.Fatal("executive response may be cached")
		}
	}
	for _, path := range []string{"/api/executive/reports", "/api/executive/reports/export?format=xlsx", "/api/executive/reports/export?format=pdf"} {
		request(path, "", http.StatusUnauthorized)
		request(path, "teacher", http.StatusForbidden)
		request(path, "admin", http.StatusForbidden)
	}
	if called != 0 {
		t.Fatal("unauthorized request reached report service")
	}
	for _, query := range []string{"year=0", "year=3001", "year=nope", "semester=0", "semester=3"} {
		request("/api/executive/reports?"+query, "executive", http.StatusBadRequest)
	}
	request("/api/executive/reports/export?format=csv", "executive", http.StatusBadRequest)
	request("/api/executive/reports/export", "executive", http.StatusBadRequest)
	for _, token := range []string{"executive", "both"} {
		request("/api/executive/reports?year=2569&semester=1", token, http.StatusOK)
	}
	request("/api/executive/reports/export?year=2569&semester=1&format=xlsx", "executive", http.StatusOK)
	request("/api/executive/reports/export?year=2569&semester=1&format=pdf", "executive", http.StatusOK)
}

func TestExecutiveReportsHTTPWithPostgreSQL(t *testing.T) {
	db := testutil.PostgreSQL(t)
	user, err := admin.NewUserService(db).CreateUser(context.Background(), admin.CreateUserInput{Username: "executive", FirstName: "ผู้บริหาร", Password: "test-password", IsExec: true})
	if err != nil {
		t.Fatal(err)
	}
	authentication := auth.New(db, time.Hour)
	login, err := authentication.Login(context.Background(), auth.LoginInput{Username: user.Username, Password: "test-password"})
	if err != nil {
		t.Fatal(err)
	}
	app := New(Dependencies{Auth: authentication, AuthConfig: testAuthConfig(), ExecutiveReports: executive.NewService(db)})
	call := func(path string, want int) (*http.Response, []byte) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(&http.Cookie{Name: "sdms_session", Value: login.Token})
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		content, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != want {
			t.Fatalf("%s: %d %s", path, res.StatusCode, content)
		}
		return res, content
	}
	_, content := call("/api/executive/reports", http.StatusOK)
	if !bytes.Contains(content, []byte(`"submission_rate":null`)) || !bytes.Contains(content, []byte(`"trend":[`)) {
		t.Fatalf("empty report: %s", content)
	}
	res, content := call("/api/executive/reports/export?format=xlsx", http.StatusOK)
	if !strings.Contains(res.Header.Get("Content-Disposition"), ".xlsx") || res.Header.Get("Cache-Control") != "private, no-store" {
		t.Fatal("spreadsheet download headers missing")
	}
	file, err := excelize.OpenReader(bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	res, content = call("/api/executive/reports/export?format=pdf", http.StatusOK)
	if res.Header.Get("Content-Type") != "application/pdf" || !bytes.HasPrefix(content, []byte("%PDF-")) {
		t.Fatal("invalid PDF download")
	}
	call("/api/executive/reports?year=2900", http.StatusNotFound)
	if err := db.Model(&user).Update("is_exec", false).Error; err != nil {
		t.Fatal(err)
	}
	call("/api/executive/reports", http.StatusForbidden)
	call("/api/executive/reports/export?format=pdf", http.StatusForbidden)
}
