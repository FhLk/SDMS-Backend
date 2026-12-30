package server

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/admin"
	"github.com/FhLk/SDMS-Backend/internal/auth"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/search"
	"github.com/FhLk/SDMS-Backend/internal/submission"
	"github.com/FhLk/SDMS-Backend/internal/testutil"
	"github.com/FhLk/SDMS-Backend/internal/upload"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

func TestSharedAvatarResponsesWithPostgreSQL(t *testing.T) {
	db := testutil.PostgreSQL(t)
	store, err := upload.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var photo bytes.Buffer
	if err := png.Encode(&photo, image.NewGray(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	key, err := store.Put(testutil.MainContext(), store.RootID(), "private-key.png", "image/png", int64(photo.Len()), bytes.NewReader(photo.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	owner := model.User{Username: "teacher", FirstName: "Teacher", AvatarKey: key, PasswordHash: "hash"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatal(err)
	}
	var division model.Division
	var year model.AcademicYear
	if err := db.First(&division).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.First(&year).Error; err != nil {
		t.Fatal(err)
	}
	topic := model.Topic{Title: "Photos", CreatedByID: owner.ID, DivisionID: division.ID, AcademicYearID: year.ID, Semester: 1, DueDate: time.Now(), Assignees: []model.TopicAssignee{{UserID: owner.ID}}}
	if err := db.Create(&topic).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Submission{TopicID: topic.ID, UserID: owner.ID, SubmittedAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}

	viewerID, adminID := uuid.New(), uuid.New()
	app := New(Dependencies{
		Auth: fakeAuthService{currentUser: func(_ context.Context, token string) (auth.Profile, error) {
			switch token {
			case "viewer":
				return auth.Profile{User: model.User{SchoolID: testutil.MainID, IDModel: model.IDModel{ID: viewerID}}}, nil
			case "admin":
				return auth.Profile{User: model.User{SchoolID: testutil.MainID, IDModel: model.IDModel{ID: adminID}, IsAdmin: true}}, nil
			default:
				return auth.Profile{}, auth.ErrUnauthenticated
			}
		}},
		AuthConfig:  testAuthConfig(),
		Avatars:     upload.NewAvatarService(store, testAuthService(t, db)),
		UserAdmin:   admin.NewUserService(db),
		Search:      search.NewService(db),
		Submissions: submission.NewService(db, store),
	})
	get := func(path, token string, status int) *http.Response {
		t.Helper()
		req := httptest.NewRequest("GET", path, nil)
		if token != "" {
			req.AddCookie(&http.Cookie{Name: "sdms_session", Value: token})
		}
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { res.Body.Close() })
		if res.StatusCode != status {
			t.Fatalf("%s: got %d, want %d", path, res.StatusCode, status)
		}
		return res
	}
	checkResponses := func(want any) {
		t.Helper()
		var users, admins []map[string]any
		var table struct {
			Rows []struct{ User map[string]any }
		}
		var results struct {
			Items []struct {
				SubmittedBy map[string]any `json:"submitted_by"`
			}
		}
		decodeSuccessData(t, get("/api/users", "viewer", 200), &users)
		decodeSuccessData(t, get("/api/admin/users", "admin", 200), &admins)
		decodeSuccessData(t, get("/api/topics/"+topic.ID.String(), "viewer", 200), &table)
		decodeSuccessData(t, get("/api/search?q=Photos", "viewer", 200), &results)
		if len(users) != 1 || len(admins) != 1 || len(table.Rows) != 1 || len(results.Items) != 1 {
			t.Fatal("expected the owner in all four responses")
		}
		for name, user := range map[string]map[string]any{"users": users[0], "admin": admins[0], "user": table.Rows[0].User, "submitted_by": results.Items[0].SubmittedBy} {
			if url, ok := user["avatar_url"]; !ok || url != want || user["avatar_key"] != nil {
				t.Errorf("%s: unexpected avatar fields: %v", name, user)
			}
		}
	}
	url := *userAvatarURL(owner)
	if !strings.HasPrefix(url, "/api/users/"+owner.ID.String()+"/avatar?v=") || strings.Contains(url, key) {
		t.Fatalf("unexpected URL: %s", url)
	}
	checkResponses(url)
	get(url, "", 401)
	get("/api/users/invalid/avatar", "viewer", 400)
	body, err := io.ReadAll(get(url, "viewer", 200).Body)
	if err != nil || !bytes.Equal(body, photo.Bytes()) {
		t.Fatalf("viewer did not receive the owner's photo: %v", err)
	}
	if err := db.Model(&owner).Update("deactivated_at", time.Now()).Error; err != nil {
		t.Fatal(err)
	}
	get(url, "viewer", 404)
	get(url, "admin", 200)
	if err := db.Model(&owner).Updates(map[string]any{"deactivated_at": nil, "avatar_key": ""}).Error; err != nil {
		t.Fatal(err)
	}
	checkResponses(nil)
	get(url, "viewer", 404)
}

func avatarRequest(t *testing.T, files ...[]byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for _, data := range files {
		part, err := form.CreateFormFile("file", "avatar.png")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("PUT", "/api/me/avatar", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	return req
}

func TestAvatarRejectsInvalidUploads(t *testing.T) {
	user := model.User{IDModel: model.IDModel{ID: uuid.New()}}
	app := New(Dependencies{Auth: authenticatedFakeService(user), AuthConfig: testAuthConfig(), Avatars: upload.NewAvatarService(nil, nil)})
	var wide bytes.Buffer
	if err := png.Encode(&wide, image.NewGray(image.Rect(0, 0, 4097, 1))); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		files  [][]byte
		status int
	}{
		{"missing", nil, 400},
		{"empty", [][]byte{nil}, 400},
		{"multiple", [][]byte{{1}, {2}}, 400},
		{"fake png", [][]byte{[]byte("<svg/>")}, 400},
		{"oversize", [][]byte{make([]byte, upload.MaxAvatarSize+1)}, 413},
		{"dimensions", [][]byte{wide.Bytes()}, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := avatarRequest(t, tc.files...)
			req.AddCookie(&http.Cookie{Name: "sdms_session", Value: "valid-session"})
			res, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if res.StatusCode != tc.status {
				t.Fatalf("status %d, want %d", res.StatusCode, tc.status)
			}
		})
	}
}

func TestAvatarLifecycleWithPostgreSQL(t *testing.T) {
	db := testutil.PostgreSQL(t)
	accounts := testAuthService(t, db)
	dir := t.TempDir()
	store, err := upload.NewLocalStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	app := New(Dependencies{Auth: accounts, AuthConfig: testAuthConfig(), Avatars: upload.NewAvatarService(store, accounts)})
	login := func(username string) string {
		t.Helper()
		hash, err := bcrypt.GenerateFromPassword([]byte("password"), bcrypt.MinCost)
		if err != nil {
			t.Fatal(err)
		}
		user := model.User{Username: username, FirstName: username, PasswordHash: string(hash)}
		if err := db.Create(&user).Error; err != nil {
			t.Fatal(err)
		}
		result, err := accounts.Login(testutil.MainContext(), auth.LoginInput{Username: username, Password: "password"})
		if err != nil {
			t.Fatal(err)
		}
		return result.Token
	}
	one, two := login("teacher.one"), login("teacher.two")
	request := func(token string, req *http.Request, status int) *http.Response {
		t.Helper()
		req.AddCookie(&http.Cookie{Name: "sdms_session", Value: token})
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { res.Body.Close() })
		if res.StatusCode != status {
			body, _ := io.ReadAll(res.Body)
			t.Fatalf("%s %s status %d, want %d: %s", req.Method, req.URL, res.StatusCode, status, body)
		}
		return res
	}
	profileURL := func(req *http.Request) string {
		t.Helper()
		var me meResponse
		decodeSuccessData(t, request(one, req, 200), &me)
		if me.AvatarURL == nil {
			return ""
		}
		return *me.AvatarURL
	}
	const path = "/api/me/avatar"
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		request("", httptest.NewRequest(method, path, nil), 401)
	}
	var photo bytes.Buffer
	if err := jpeg.Encode(&photo, image.NewGray(image.Rect(0, 0, 1024, 512)), nil); err != nil {
		t.Fatal(err)
	}
	first := profileURL(avatarRequest(t, photo.Bytes()))
	if !strings.HasPrefix(first, path+"?v=") || first != profileURL(httptest.NewRequest("GET", "/api/me", nil)) {
		t.Fatalf("unexpected avatar URL %q", first)
	}
	request(two, httptest.NewRequest("GET", first, nil), 404)
	res := request(one, httptest.NewRequest("GET", first, nil), 200)
	if res.Header.Get("Content-Type") != "image/png" || res.Header.Get("Cache-Control") != "private, no-store" || res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers: %v", res.Header)
	}
	img, err := png.Decode(res.Body)
	if err != nil || img.Bounds() != image.Rect(0, 0, 512, 256) {
		t.Fatalf("invalid resized image: %v", err)
	}
	second := profileURL(avatarRequest(t, photo.Bytes()))
	if first == second || second == "" {
		t.Fatal("replacement did not change the URL")
	}
	if err := db.Exec("ALTER TABLE audit_logs ADD CONSTRAINT reject_avatar CHECK (action <> 'user.profile_updated') NOT VALID").Error; err != nil {
		t.Fatal(err)
	}
	request(one, avatarRequest(t, photo.Bytes()), 500)
	if err := db.Exec("ALTER TABLE audit_logs DROP CONSTRAINT reject_avatar").Error; err != nil {
		t.Fatal(err)
	}
	if second != profileURL(httptest.NewRequest("GET", "/api/me", nil)) {
		t.Fatal("failed replacement changed the avatar")
	}
	request(one, httptest.NewRequest("GET", second, nil), 200)
	if files, err := os.ReadDir(filepath.Join(dir, "avatars")); err != nil || len(files) != 1 {
		t.Fatalf("expected only the current file: %v, %v", files, err)
	}
	if profileURL(httptest.NewRequest("DELETE", path, nil)) != "" {
		t.Fatal("deleted avatar still has a URL")
	}
	request(one, httptest.NewRequest("GET", second, nil), 404)
	if files, err := os.ReadDir(filepath.Join(dir, "avatars")); err != nil || len(files) != 0 {
		t.Fatalf("unused files: %v, %v", files, err)
	}
}
