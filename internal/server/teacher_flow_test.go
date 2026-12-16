package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/admin"
	"github.com/FhLk/SDMS-Backend/internal/auth"
	"github.com/FhLk/SDMS-Backend/internal/executive"
	"github.com/FhLk/SDMS-Backend/internal/home"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/notification"
	"github.com/FhLk/SDMS-Backend/internal/portfolio"
	"github.com/FhLk/SDMS-Backend/internal/submission"
	"github.com/FhLk/SDMS-Backend/internal/testutil"
	"github.com/FhLk/SDMS-Backend/internal/topic"
	"github.com/FhLk/SDMS-Backend/internal/upload"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

func TestTeacherWorkflowWithPostgreSQL(t *testing.T) {
	db := testutil.PostgreSQL(t)
	ctx := context.Background()
	accounts := admin.NewUserService(db)
	createUser := func(username string, isAdmin bool) model.User {
		t.Helper()
		u, err := accounts.CreateUser(ctx, admin.CreateUserInput{Username: username, FirstName: username, Password: "test-password", IsAdmin: isAdmin})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	manager, teacher, other := createUser("manager", true), createUser("teacher", false), createUser("other", false)
	authentication := auth.New(db, time.Hour)
	login := func(username string) string {
		t.Helper()
		l, err := authentication.Login(ctx, auth.LoginInput{Username: username, Password: "test-password"})
		if err != nil {
			t.Fatal(err)
		}
		return l.Token
	}
	token, otherToken, secondToken := login("teacher"), login("other"), login("teacher")
	store, err := upload.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	uploads := upload.NewService(db, store, time.Hour)
	submissions := submission.NewService(db, store)
	topics := topic.NewService(db)
	var division model.Division
	if err := db.Order("sort_order").First(&division).Error; err != nil {
		t.Fatal(err)
	}
	local := time.Now().In(time.FixedZone("Bangkok", 7*60*60))
	due := local.Format("2006-01-02")
	assignees := []uuid.UUID{teacher.ID, other.ID}
	work, err := topics.Create(ctx, topic.CreateInput{DivisionID: division.ID, CreatedByID: manager.ID, Title: "งานลับ", DueDate: due, IsSecret: true, AssigneeIDs: &assignees,
		Fields: []topic.FieldInput{{Position: 1, Type: model.FieldText, Label: "รายละเอียด", Required: true}, {Position: 2, Type: model.FieldFile, Label: "หลักฐาน", Required: true}, {Position: 3, Type: model.FieldLink, Label: "ลิงก์หลักฐาน", Required: true}}})
	if err != nil {
		t.Fatal(err)
	}
	app := New(Dependencies{Auth: authentication, AuthConfig: testAuthConfig(), AccountSelf: authentication, Drafts: submissions, Notifications: notification.NewService(db), Submissions: submissions, Uploads: uploads, Topics: topics, Home: home.NewService(db), Portfolio: portfolio.NewService(db, store), DivisionReports: executive.NewService(db)})
	call := func(method, path, session string, input any, want int) (*http.Response, []byte) {
		t.Helper()
		var data []byte
		if input != nil {
			data, _ = json.Marshal(input)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(data))
		if input != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if session != "" {
			req.AddCookie(&http.Cookie{Name: "sdms_session", Value: session})
		}
		res, err := app.Test(req, fiber.TestConfig{Timeout: 15 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != want {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, res.StatusCode, want, body)
		}
		return res, body
	}
	base := "/api/topics/" + work.ID.String()
	for _, path := range []string{"/api/me/notifications", base + "/my-draft"} {
		call("GET", path, "", nil, 401)
	}
	call("PATCH", "/api/me", token, map[string]any{"first_name": "ชื่อใหม่", "is_admin": true}, 400)
	call("PATCH", "/api/me", token, map[string]any{"user_id": other.ID, "first_name": "ชื่อใหม่"}, 400)
	_, body := call("PATCH", "/api/me", token, map[string]any{"prefix": "นาย", "first_name": "ชื่อใหม่", "last_name": "ทดสอบ"}, 200)
	if !bytes.Contains(body, []byte(`"role":"teacher"`)) || bytes.Contains(body, []byte("password_hash")) {
		t.Fatal("profile leaks or elevates role")
	}
	call("POST", "/api/topics", token, map[string]any{"division_id": division.ID, "title": "Unauthorized", "due_date": due, "fields": []map[string]any{{"type": "text", "label": "คำตอบ"}}}, 403)
	call("GET", "/api/admin/audit-logs", token, nil, 403)
	call("GET", "/api/divisions/"+division.Code+"/reports", token, nil, 403)
	_, body = call("GET", "/api/home", token, nil, 200)
	if !bytes.Contains(body, []byte(`"near_due_count":1`)) || !bytes.Contains(body, []byte(`"overview":null`)) {
		t.Fatalf("personal dashboard: %s", body)
	}
	_, body = call("GET", "/api/me/notifications", token, nil, 200)
	var inbox struct {
		Data notification.Page `json:"data"`
	}
	if err := json.Unmarshal(body, &inbox); err != nil {
		t.Fatal(err)
	}
	if len(inbox.Data.Items) != 2 || inbox.Data.UnreadCount != 2 {
		t.Fatalf("inbox: %s", body)
	}
	firstNotice := inbox.Data.Items[0].ID
	call("POST", "/api/me/notifications/"+firstNotice.String()+"/read", otherToken, nil, 404)
	call("POST", "/api/me/notifications/"+firstNotice.String()+"/read", token, nil, 200)
	_, body = call("GET", "/api/me/notifications?limit=1&unread_only=true", token, nil, 200)
	if err := json.Unmarshal(body, &inbox); err != nil {
		t.Fatal(err)
	}
	if inbox.Data.UnreadCount != 1 || len(inbox.Data.Items) != 1 {
		t.Fatal("read state did not persist")
	}
	newDue := local.AddDate(0, 0, 2).Format("2006-01-02")
	if _, err := topics.Update(ctx, work.ID, topic.UpdateInput{DueDate: &newDue}); err != nil {
		t.Fatal(err)
	}
	_, body = call("GET", "/api/me/notifications", token, nil, 200)
	if !bytes.Contains(body, []byte(`"kind":"deadline_changed"`)) {
		t.Fatalf("deadline change missing: %s", body)
	}
	_, body = call("GET", base+"/my-draft", token, nil, 200)
	if !bytes.Contains(body, []byte(`"draft":null`)) {
		t.Fatal("unexpected draft")
	}
	values := map[string]any{}
	_, body = call("PUT", base+"/my-draft", token, map[string]any{"values": values, "revision": 0, "user_id": other.ID}, 200)
	if !bytes.Contains(body, []byte(`"revision":1`)) {
		t.Fatalf("draft revision: %s", body)
	}
	_, body = call("GET", base+"/my-draft", otherToken, nil, 200)
	if !bytes.Contains(body, []byte(`"draft":null`)) {
		t.Fatal("other teacher read draft")
	}
	call("PUT", base+"/my-draft", token, map[string]any{"values": values, "revision": 0}, 409)
	call("PUT", base+"/my-submission", token, map[string]any{"values": values}, 400)
	_, body = call("GET", "/api/me/pending", token, nil, 200)
	if !bytes.Contains(body, []byte(work.ID.String())) {
		t.Fatal("draft counted as submitted")
	}
	file, err := uploads.Upload(ctx, upload.UploadInput{TopicID: work.ID, FieldID: work.Fields[1].ID, UploadedByID: teacher.ID, OriginalName: "evidence.txt", MimeType: "text/plain", SizeHint: 8, Content: strings.NewReader("evidence")})
	if err != nil {
		t.Fatal(err)
	}
	values[work.Fields[1].ID.String()] = []string{file.ID.String()}
	link := "https://drive.google.com/file/d/secret-evidence/view?usp=sharing"
	values[work.Fields[2].ID.String()] = link
	call("PUT", base+"/my-draft", token, map[string]any{"values": values, "revision": 1}, 200)
	_, body = call("GET", base+"/my-draft", token, nil, 200)
	if !bytes.Contains(body, []byte(link)) {
		t.Fatalf("draft link missing: %s", body)
	}
	if err := db.Model(&file).Update("created_at", time.Now().Add(-48*time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	if n, err := uploads.CleanupExpired(ctx); err != nil || n != 0 {
		t.Fatalf("draft file expired: %d %v", n, err)
	}
	call("DELETE", "/api/uploads/"+file.ID.String(), token, nil, 409)
	_, body = call("GET", "/api/files/"+file.ID.String(), token, nil, 200)
	if string(body) != "evidence" {
		t.Fatal("draft download differs")
	}
	call("GET", "/api/files/"+file.ID.String(), otherToken, nil, 404)
	values[work.Fields[0].ID.String()] = "งานของฉัน"
	values[work.Fields[2].ID.String()] = "javascript:alert(1)"
	call("PUT", base+"/my-submission", token, map[string]any{"values": values}, 400)
	values[work.Fields[2].ID.String()] = link
	_, body = call("PUT", base+"/my-submission", token, map[string]any{"values": values}, 200)
	if !bytes.Contains(body, []byte(link)) {
		t.Fatalf("submitted link missing: %s", body)
	}
	var submitted struct {
		Data mySubmissionResponse `json:"data"`
	}
	if err := json.Unmarshal(body, &submitted); err != nil {
		t.Fatal(err)
	}
	firstTime := submitted.Data.Submission.SubmittedAt
	_, body = call("GET", base+"/my-draft", token, nil, 200)
	if !bytes.Contains(body, []byte(`"draft":null`)) {
		t.Fatal("submitted draft not cleared")
	}
	values[work.Fields[0].ID.String()] = "แก้ไขงาน"
	_, body = call("PUT", base+"/my-submission", token, map[string]any{"values": values}, 200)
	json.Unmarshal(body, &submitted)
	if !submitted.Data.Submission.SubmittedAt.Equal(firstTime) {
		t.Fatal("first submitted time changed")
	}
	call("GET", "/api/files/"+file.ID.String(), otherToken, nil, 403)
	_, body = call("GET", base, otherToken, nil, 200)
	if bytes.Contains(body, []byte("แก้ไขงาน")) || bytes.Contains(body, []byte(link)) {
		t.Fatal("secret answer exposed")
	}
	_, body = call("GET", "/api/me/notifications", token, nil, 200)
	if bytes.Contains(body, []byte(`"kind":"due_soon"`)) {
		t.Fatal("submitted work still reminds")
	}
	_, body = call("GET", "/api/me/submissions?semester=3", token, nil, 400)
	_, body = call("GET", "/api/me/submissions?semester="+strconv.Itoa(int(work.Semester))+"&division="+division.Code, token, nil, 200)
	if !bytes.Contains(body, []byte("แก้ไขงาน")) {
		t.Fatal("filtered portfolio missing own work")
	}
	_, body = call("GET", "/api/me/submissions?division=missing", token, nil, 200)
	if bytes.Contains(body, []byte(work.ID.String())) {
		t.Fatal("division filter ignored")
	}
	_, body = call("GET", "/api/me/files.zip?division="+division.Code, token, nil, 200)
	archive, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil || len(archive.File) != 1 {
		t.Fatalf("ZIP export: %v", err)
	}
	if _, err := topics.SetOpen(ctx, work.ID, false); err != nil {
		t.Fatal(err)
	}
	call("PUT", base+"/my-submission", token, map[string]any{"values": values}, 409)
	call("PUT", base+"/my-draft", token, map[string]any{"values": values, "revision": 0}, 409)
	call("POST", "/api/me/password", token, map[string]any{"current_password": "wrong", "new_password": "new-password"}, 400)
	res, _ := call("POST", "/api/me/password", token, map[string]any{"current_password": "test-password", "new_password": "new-password"}, 200)
	if len(res.Cookies()) != 1 || res.Cookies()[0].MaxAge != -1 {
		t.Fatal("password change did not clear cookie")
	}
	call("GET", "/api/me", token, nil, 401)
	call("GET", "/api/me", secondToken, nil, 401)
	call("GET", "/api/me", otherToken, nil, 200)
	call("POST", "/api/auth/login", "", map[string]any{"username": "teacher", "password": "test-password"}, 401)
	call("POST", "/api/auth/login", "", map[string]any{"username": "teacher", "password": "new-password"}, 200)
}
