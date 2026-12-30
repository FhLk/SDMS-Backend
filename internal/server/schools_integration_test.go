package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/admin"
	"github.com/FhLk/SDMS-Backend/internal/config"
	"github.com/FhLk/SDMS-Backend/internal/division"
	"github.com/FhLk/SDMS-Backend/internal/executive"
	"github.com/FhLk/SDMS-Backend/internal/home"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/notification"
	"github.com/FhLk/SDMS-Backend/internal/portfolio"
	"github.com/FhLk/SDMS-Backend/internal/school"
	"github.com/FhLk/SDMS-Backend/internal/search"
	"github.com/FhLk/SDMS-Backend/internal/storagecleanup"
	"github.com/FhLk/SDMS-Backend/internal/submission"
	"github.com/FhLk/SDMS-Backend/internal/tenant"
	"github.com/FhLk/SDMS-Backend/internal/testutil"
	"github.com/FhLk/SDMS-Backend/internal/topic"
	"github.com/FhLk/SDMS-Backend/internal/upload"
	"gorm.io/gorm"
)

// Exercise the real S3 SDK against loopback only, checking both credentials and bucket.
func testBuckets(t *testing.T) (config.UploadConfig, func(string) string) {
	var mu sync.Mutex
	objects := map[string]string{}
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		path := r.URL.Path
		bucket, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
		if (bucket != "main" && bucket != "school2") || !strings.Contains(r.Header.Get("Authorization"), "Credential="+bucket+"/") || !strings.HasPrefix(path, "/"+bucket+"/sdms/") {
			t.Errorf("bad storage route %s", path)
			w.WriteHeader(400)
			return
		}
		switch r.Method {
		case "PUT":
			v, _ := io.ReadAll(r.Body)
			objects[path] = string(v)
		case "GET":
			v, ok := objects[path]
			if !ok {
				w.WriteHeader(404)
				return
			}
			io.WriteString(w, v)
		case "DELETE":
			delete(objects, path)
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
	}))
	t.Cleanup(fake.Close)
	cfg := func(bucket string) config.R2Config {
		return config.R2Config{AccountID: bucket, AccessKeyID: bucket, SecretAccessKey: "fake", Bucket: bucket, Prefix: "sdms", Endpoint: fake.URL}
	}
	return config.UploadConfig{Driver: "r2", R2: cfg("main"), SchoolR2: map[string]config.R2Config{"school2": cfg("school2")}}, func(key string) string { mu.Lock(); defer mu.Unlock(); return objects[key] }
}

type campus struct {
	model.School
	manager, teacher model.User
	division         model.Division
	work             model.Topic
	note             model.Notification
	file             model.File
}

func TestSchoolIsolation(t *testing.T) {
	db := testutil.PostgreSQL(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const password = "local-password"
	ctx := t.Context()
	cfg, object := testBuckets(t)
	store := upload.NewResolver(db, cfg)
	authentication := testAuthService(t, db)
	users := admin.NewUserService(db)
	if _, err := users.ListUsers(ctx); !errors.Is(err, tenant.ErrMissing) {
		t.Fatalf("missing tenant was not rejected: %v", err)
	}
	org := admin.NewOrganizationService(db)
	topics := topic.NewService(db)
	uploads := upload.NewService(db, store, time.Hour)
	submissions := submission.NewService(db, store)
	app := New(Dependencies{
		Auth:               authentication,
		AccountSelf:        authentication,
		AuthConfig:         testAuthConfig(),
		UserAdmin:          users,
		OrganizationAdmin:  org,
		AdminInsights:      admin.NewInsightsService(db),
		Avatars:            upload.NewAvatarService(store, authentication),
		Drafts:             submissions,
		Notifications:      notification.NewService(db),
		Topics:             topics,
		Uploads:            uploads,
		Submissions:        submissions,
		Home:               home.NewService(db),
		Portfolio:          portfolio.NewService(db, store),
		Search:             search.NewService(db),
		ExecutiveReports:   executive.NewService(db),
		DivisionReports:    executive.NewService(db),
		DivisionMonitoring: division.NewService(db),
	})
	var a, b campus
	must(db.Where("code=?", "main").Take(&a.School).Error)
	input := school.Input{Code: "school2", Name: "Second", Admin: admin.CreateInput{Username: "school2admin", FirstName: "school2admin", Password: password}}
	var err error
	b.School, err = school.Create(ctx, db, input)
	must(err)
	input.Code = "rollback"
	if _, err := school.Create(ctx, db, input); err == nil {
		t.Fatal("accepted duplicate username")
	}
	var count int64
	must(db.Model(&model.School{}).Count(&count).Error)
	if count != 2 {
		t.Fatal("incomplete provisioning rollback")
	}
	for _, c := range []*campus{&a, &b} {
		local := tenant.WithSchool(ctx, c.ID)
		if c == &a {
			_, err := admin.Create(local, db, admin.CreateInput{Username: "mainadmin", FirstName: "mainadmin", Password: password})
			must(err)
		}
		must(db.Where("school_id=? AND is_admin", c.ID).Take(&c.manager).Error)
		must(db.Model(&c.manager).Update("is_exec", true).Error)
		c.teacher, err = users.CreateUser(local, admin.CreateUserInput{Username: c.Code + "teacher", FirstName: c.Code + "teacher", Password: password})
		must(err)
		c.division, err = org.SetDivisionHead(local, "aca", c.teacher.ID)
		must(err)
		c.work, err = topics.Create(local, topic.CreateInput{DivisionID: c.division.ID, CreatedByID: c.manager.ID, Title: c.Code + "work", DueDate: "2099-12-30", Fields: []topic.FieldInput{{Position: 1, Type: "file", Label: "Evidence", Required: true}}})
		must(err)
		if len(c.work.Assignees) != 1 || c.work.Assignees[0].UserID != c.teacher.ID {
			t.Fatal("wrong assignees")
		}
		_, err = notification.NewService(db).List(local, c.teacher.ID, notification.Filter{})
		must(err)
		must(db.Where("user_uuid=?", c.teacher.ID).Take(&c.note).Error)
	}

	type form struct {
		filename, data string
		fields         map[string]string
	}
	seen := map[string]bool{}
	var other *campus
	var cookie string
	call := func(token, method, path string, input any, status int) []byte {
		t.Helper()
		var body bytes.Buffer
		contentType := "application/json"
		if data, ok := input.(form); ok {
			writer := multipart.NewWriter(&body)
			for k, v := range data.fields {
				must(writer.WriteField(k, v))
			}
			part, e := writer.CreateFormFile("file", data.filename)
			must(e)
			_, e = io.WriteString(part, data.data)
			must(e)
			must(writer.Close())
			contentType = writer.FormDataContentType()
		} else if input != nil {
			must(json.NewEncoder(&body).Encode(input))
		}
		url := "/api" + path
		if other != nil {
			sep := "?"
			if strings.Contains(url, "?") {
				sep = "&"
			}
			url += sep + "school_id=" + other.ID.String()
		}
		req := httptest.NewRequest(method, url, &body)
		req.Header.Set("Content-Type", contentType)
		if other != nil {
			req.Header.Set("X-School-ID", other.ID.String())
		}
		if token != "" {
			req.AddCookie(&http.Cookie{Name: "sdms_session", Value: token})
		}
		res, e := app.Test(req)
		must(e)
		defer res.Body.Close()
		raw, e := io.ReadAll(res.Body)
		must(e)
		if res.StatusCode != status {
			t.Fatalf("%s %s: got %d want %d %.250s", method, path, res.StatusCode, status, raw)
		}
		if other != nil {
			for _, marker := range []string{other.teacher.ID.String(), other.manager.ID.String(), other.work.ID.String(), other.teacher.Username, other.work.Title, other.division.ID.String()} {
				if bytes.Contains(raw, []byte(marker)) {
					t.Fatalf("leak on %s %s: %s", method, path, marker)
				}
			}
		}
		for _, v := range res.Cookies() {
			if v.Name == "sdms_session" {
				cookie = v.Value
			}
		}
		for _, route := range app.GetRoutes(true) {
			if method != route.Method {
				continue
			}
			parts := strings.Split(route.Path, "/")
			actual := strings.Split(req.URL.Path, "/")
			if len(parts) != len(actual) {
				continue
			}
			match := true
			for i, v := range parts {
				if !strings.HasPrefix(v, ":") && v != actual[i] {
					match = false
				}
			}
			if match {
				seen[method+" "+route.Path] = true
			}
		}
		return raw
	}
	login := func(user model.User) string {
		t.Helper()
		cookie = ""
		call("", "POST", "/auth/login", map[string]any{"username": user.Username, "password": password}, 200)
		if cookie == "" {
			t.Fatal("missing cookie")
		}
		return cookie
	}
	var avatar bytes.Buffer
	must(png.Encode(&avatar, image.NewRGBA(image.Rect(0, 0, 4, 4))))
	for _, pair := range [][2]*campus{{&a, &b}, {&b, &a}} {
		c := pair[0]
		other = pair[1]
		teacher := login(c.teacher)
		call(teacher, "PUT", "/me/avatar", form{"photo.png", avatar.String(), nil}, 200)
		call(teacher, "GET", "/me/avatar", nil, 200)
		data := form{"test.txt", c.Code + "-evidence", map[string]string{"topic_id": c.work.ID.String(), "field_id": c.work.Fields[0].ID.String()}}
		call(teacher, "POST", "/uploads", data, 200)
		must(db.Where("topic_uuid=?", c.work.ID).Take(&c.file).Error)
		if object("/"+c.Code+"/"+c.file.ObjectKey) != data.data {
			t.Fatal("wrong bucket for uploaded file")
		}
	}
	for _, pair := range [][2]*campus{{&a, &b}, {&b, &a}} {
		c := pair[0]
		other = pair[1]
		teacher, manager := login(c.teacher), login(c.manager)
		as := func(token, method, path string, input any, expected int) []byte {
			t.Helper()
			return call(token, method, path, input, expected)
		}
		as("", "GET", "/health", nil, 200)
		for _, path := range []string{"/me", "/me/notifications", "/users", "/years", "/divisions", "/divisions/aca/topics", "/me/pending", "/home", "/divisions/aca/stats", "/divisions/aca/dashboard", "/divisions/aca/audit-logs", "/divisions/aca/reports", "/divisions/aca/reports/export?format=xlsx", "/me/submissions", "/search?q=work"} {
			as(teacher, "GET", path, nil, 200)
		}
		for _, path := range []string{"/executive/reports", "/executive/reports/export?format=pdf", "/admin/overview", "/admin/audit-logs", "/admin/users", "/admin/users/import/template.csv", "/admin/users/import/template.xlsx", "/admin/divisions", "/admin/years"} {
			as(manager, "GET", path, nil, 200)
		}
		var summary struct{ Data admin.Overview }
		must(json.Unmarshal(as(manager, "GET", "/admin/overview", nil, 200), &summary))
		if summary.Data.Users.Total != 2 || summary.Data.Topics.Total != 1 || summary.Data.Storage.Files != 1 {
			t.Fatalf("incorrect per-school totals: %+v", summary)
		}
		as(teacher, "PATCH", "/me", map[string]any{"last_name": "updated"}, 200)
		foreign := "/topics/" + other.work.ID.String()
		for _, suffix := range []string{"", "/my-draft", "/my-submission", "/pending-names"} {
			as(teacher, "GET", foreign+suffix, nil, 404)
		}
		as(manager, "PATCH", foreign, map[string]any{"title": "bad"}, 404)
		as(manager, "POST", foreign+"/close", nil, 404)
		as(manager, "POST", foreign+"/reopen", nil, 404)
		as(manager, "DELETE", foreign, nil, 404)
		values := map[string]any{"revision": 0, "values": map[string]any{}}
		as(teacher, "PUT", foreign+"/my-draft", values, 404)
		as(teacher, "DELETE", foreign+"/my-draft", nil, 404)
		as(teacher, "PUT", foreign+"/my-submission", map[string]any{"values": map[string]any{}}, 404)
		as(teacher, "POST", "/me/notifications/"+other.note.ID.String()+"/read", nil, 404)
		as(teacher, "GET", "/users/"+other.teacher.ID.String()+"/avatar", nil, 404)
		as(teacher, "GET", "/files/"+other.file.ID.String(), nil, 404)
		as(teacher, "DELETE", "/uploads/"+other.file.ID.String(), nil, 404)
		as(teacher, "POST", "/uploads", form{"bad.txt", "bad", map[string]string{"topic_id": other.work.ID.String(), "field_id": other.work.Fields[0].ID.String()}}, 404)
		user := "/admin/users/" + other.teacher.ID.String()
		as(manager, "PATCH", user, map[string]any{"first_name": "bad"}, 404)
		as(manager, "POST", user+"/password", map[string]any{"password": "wrong-password"}, 404)
		as(manager, "PUT", "/admin/divisions/aca/head", map[string]any{"user_id": other.teacher.ID}, 404)
		as(manager, "POST", "/topics", map[string]any{"division_id": other.division.ID, "title": "bad", "due_date": "2099-12-31", "fields": []map[string]any{{"position": 1, "label": "one", "type": "text"}}}, 404)
		as(manager, "POST", "/admin/users", map[string]any{"username": c.Code + "extra", "password": password, "first_name": "Extra", "school_id": other.ID}, 200)
		as(manager, "POST", "/admin/users/import", form{"people.csv", "คำนำหน้า,ชื่อ,นามสกุล,username,รหัสผ่านเริ่มต้น\nนาย,Import,User," + c.Code + "import,local-password\n", nil}, 200)
		var created int64
		must(db.Model(&model.User{}).Where("school_id=? AND username IN ?", c.ID, []string{c.Code + "extra", c.Code + "import"}).Count(&created).Error)
		if created != 2 {
			t.Fatal("wrong ownership on create/import")
		}
		var extra model.User
		must(db.Where("username=?", c.Code+"extra").Take(&extra).Error)
		extraSession := login(extra)
		// A correctly signed JWT whose school no longer matches the account is invalid.
		must(db.Model(&extra).Update("school_id", other.ID).Error)
		as(extraSession, "GET", "/me", nil, 401)
		must(db.Model(&extra).Update("school_id", c.ID).Error)
		extraSession = login(extra)
		as(manager, "PATCH", "/admin/users/"+extra.ID.String(), map[string]any{"is_active": false}, 200)
		as(extraSession, "GET", "/me", nil, 401)
		as(manager, "PATCH", "/admin/users/"+extra.ID.String(), map[string]any{"is_active": true}, 200)
		as(extraSession, "GET", "/me", nil, 401)
		extraSession = login(extra)
		as(manager, "POST", "/admin/users/"+extra.ID.String()+"/password", map[string]any{"password": "replacement"}, 200)
		as(extraSession, "GET", "/me", nil, 401)
		as(manager, "POST", "/admin/users", map[string]any{"username": other.teacher.Username, "password": password, "first_name": "Duplicate"}, 409)
		as(manager, "PATCH", "/admin/users/"+c.manager.ID.String(), map[string]any{"is_admin": false}, 409)
		as(manager, "POST", "/admin/years", map[string]any{"year": 2800}, 200)
		as(manager, "POST", "/admin/years/2800/current", map[string]any{"current_semester": 2}, 200)
		must(db.Model(&c.manager).Update("is_exec", false).Error)
		as(manager, "GET", "/executive/reports", nil, 403)
		must(db.Model(&c.manager).Update("is_admin", false).Error)
		as(manager, "GET", "/admin/users", nil, 403)
		must(db.Model(&c.manager).Updates(map[string]any{"is_exec": true, "is_admin": true}).Error)
		as(manager, "POST", "/auth/logout", nil, 200)
		as(manager, "GET", "/me", nil, 401)
	}
	for _, pair := range [][2]*campus{{&a, &b}, {&b, &a}} {
		c := pair[0]
		other = pair[1]
		teacher := login(c.teacher)
		as := func(method, path string, input any, status int) []byte {
			t.Helper()
			return call(teacher, method, path, input, status)
		}
		base := "/topics/" + c.work.ID.String()
		answers := map[string]any{c.work.Fields[0].ID.String(): []string{c.file.ID.String()}}
		as("PUT", base+"/my-submission", map[string]any{"values": answers}, 200)
		if string(as("GET", "/files/"+c.file.ID.String(), nil, 200)) != c.Code+"-evidence" {
			t.Fatal("download data mismatch")
		}
		raw := as("GET", "/me/files.zip", nil, 200)
		z, e := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		must(e)
		if len(z.File) != 1 {
			t.Fatalf("wrong ZIP size %d", len(z.File))
		}
		file, e := z.File[0].Open()
		must(e)
		content, e := io.ReadAll(file)
		must(e)
		must(file.Close())
		if string(content) != c.Code+"-evidence" {
			t.Fatal("archive data mismatch")
		}
		as("DELETE", "/me/avatar", nil, 200)
		as("POST", "/me/password", map[string]any{"current_password": password, "new_password": "changed-password"}, 200)
		as("GET", "/me", nil, 401)
	}
	for _, route := range app.GetRoutes(true) {
		if strings.HasPrefix(route.Path, "/api/") && route.Method != "HEAD" && !seen[route.Method+" "+route.Path] {
			t.Errorf("untested %s %s", route.Method, route.Path)
		}
	}
	t.Logf("exercised %d routes", len(seen))
	for _, pair := range [][2]*campus{{&a, &b}, {&b, &a}} {
		c := pair[0]
		other = pair[1]
		manager := login(c.manager)
		result := call(manager, "GET", "/search?q=work", nil, 200)
		if !bytes.Contains(result, []byte(c.file.ID.String())) {
			t.Fatal("own file absent from search")
		}
		call(manager, "GET", "/search?q="+other.work.Title, nil, 200)
		call(manager, "GET", "/topics/"+c.work.ID.String(), nil, 200)
		var original model.Topic
		must(db.Where("uuid=?", c.work.ID).Take(&original).Error)
		if original.Title != c.work.Title || !original.IsOpen {
			t.Fatal("unauthorized modification")
		}
		var yearCount int64
		must(db.Model(&model.AcademicYear{}).Where("school_id=? AND year=2800 AND is_current", c.ID).Count(&yearCount).Error)
		if yearCount != 1 {
			t.Fatal("current year changed by another school")
		}
	}

}

func TestSchoolStorageRetry(t *testing.T) {
	db := testutil.PostgreSQL(t)
	cfg, object := testBuckets(t)
	store := upload.NewResolver(db, cfg)
	second := model.School{Code: "school2", Name: "Second"}
	if err := db.Create(&second).Error; err != nil {
		t.Fatal(err)
	}
	a, b := testutil.MainContext(), tenant.WithSchool(t.Context(), second.ID)
	const key = "sdms/shared.txt"
	var wg sync.WaitGroup
	for _, pair := range []struct {
		ctx   context.Context
		value string
	}{{a, "main"}, {b, "school2"}} {
		wg.Go(func() {
			k, err := store.Put(pair.ctx, "sdms", "shared.txt", "text/plain", int64(len(pair.value)), strings.NewReader(pair.value))
			if err != nil || k != key {
				t.Errorf("write: %s %v", k, err)
				return
			}
			body, err := store.Open(pair.ctx, key)
			if err != nil {
				t.Error(err)
				return
			}
			defer body.Close()
			raw, err := io.ReadAll(body)
			if err != nil || string(raw) != pair.value {
				t.Error("cross-school file read")
			}
			if err := storagecleanup.Transaction(pair.ctx, db, nil, "", func(_ *gorm.DB, enqueue storagecleanup.Enqueue) error { return enqueue(key) }); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	cfg.SchoolR2 = nil
	unavailable := upload.NewResolver(db, cfg)
	if _, err := unavailable.Open(b, key); !errors.Is(err, upload.ErrSchoolStorage) {
		t.Fatalf("missing configuration: %v", err)
	}
	service := upload.NewService(db, unavailable, time.Hour)
	if n, err := service.CleanupDeletions(t.Context()); err == nil || n != 1 {
		t.Fatalf("cleanup: %d %v", n, err)
	}
	if object("/main/"+key) != "" || object("/school2/"+key) != "school2" {
		t.Fatal("deleted wrong object")
	}
	var jobs []model.StorageDeletion
	if err := db.Find(&jobs).Error; err != nil || len(jobs) != 1 || jobs[0].SchoolID != second.ID || jobs[0].Attempts != 1 {
		t.Fatalf("retry: %+v %v", jobs, err)
	}
	if err := db.Model(&jobs[0]).Update("next_retry_at", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	if n, err := upload.NewService(db, store, time.Hour).CleanupDeletions(t.Context()); err != nil || n != 1 || object("/school2/"+key) != "" {
		t.Fatalf("retry: %d %v", n, err)
	}
}
