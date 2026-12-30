package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

func TestSourceValidation(t *testing.T) {
	for _, dsn := range []string{"", "postgres://user:hidden@db.example/db?sslmode=disable", "postgres://user:hidden@db.example:6543/db?sslmode=require", "postgres://user:hidden@db.example/db?sslmode=require&host=other"} {
		if _, err := databaseConfig(dsn); err == nil || strings.Contains(err.Error(), "hidden") {
			t.Fatal("accepted unsafe URL or leaked credentials")
		}
	}
	cfg, err := databaseConfig("postgres://user:p%40ss@localhost:5432/db?sslmode=disable&TimeZone=Asia/Bangkok&search_path=sdms")
	if err != nil || cfg.Password != "p@ss" || strings.Contains(cfg.ConnString(), "search_path") {
		t.Fatal("URL conversion failed")
	}
	for _, key := range []string{"", "/file", "sdms/../outside", "sdms//x", "sdms/a\\b", "../other", "sdms/."} {
		if safeKey(key) {
			t.Fatalf("unsafe key: %s", key)
		}
	}
	items := []object{{Key: "sdms/1", Size: 5}, {Key: "sdms/avatar", Size: 10}, {Key: "sdms/unlinked", Size: 4}}
	if err := checkInventory(items, map[string]int64{"sdms/1": 5, "sdms/avatar": 0}); err != nil {
		t.Fatal(err)
	}
	for _, refs := range []map[string]int64{{"sdms/absent": 5}, {"sdms/1": 8}} {
		if checkInventory(items, refs) == nil {
			t.Fatal("accepted invalid inventory")
		}
	}
	if checkInventory(append(items, items[0]), nil) == nil {
		t.Fatal("accepted duplicate")
	}
}

func configureFakeBucket(t *testing.T, prefix, url, name string) {
	t.Helper()
	t.Setenv(prefix+"R2_ENDPOINT", url)
	t.Setenv(prefix+"R2_ACCESS_KEY_ID", "test")
	t.Setenv(prefix+"R2_SECRET_ACCESS_KEY", "test")
	t.Setenv(prefix+"R2_BUCKET", name)
}

func TestR2PaginationAndConditionalRead(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/sdms/first") {
			if r.Header.Get("If-Match") != "\"v1\"" {
				t.Error("missing ETag condition")
			}
			w.Header().Set("Content-Type", "application/pdf")
			fmt.Fprint(w, "pdf")
			return
		}
		if r.URL.Query().Get("prefix") != "sdms/" {
			t.Error("missing prefix filter")
		}
		if r.URL.Query().Get("continuation-token") == "" {
			fmt.Fprint(w, `<ListBucketResult><IsTruncated>true</IsTruncated><NextContinuationToken>more</NextContinuationToken><Contents><Key>sdms/first</Key><Size>3</Size><ETag>"v1"</ETag></Contents></ListBucketResult>`)
		} else {
			fmt.Fprint(w, `<ListBucketResult><IsTruncated>false</IsTruncated><Contents><Key>sdms/other</Key><Size>5</Size><ETag>"v2"</ETag></Contents></ListBucketResult>`)
		}
	}))
	defer s.Close()
	configureFakeBucket(t, "", s.URL, "files")
	b, err := openBucket("", "sdms")
	if err != nil {
		t.Fatal(err)
	}
	items, err := b.inventory(t.Context(), false)
	if err != nil || len(items) != 2 {
		t.Fatalf("pagination: %v %d", err, len(items))
	}
	body, err := b.getVersion(t.Context(), &items[0])
	if err != nil || items[0].ContentType != "application/pdf" || string(body) != "pdf" {
		t.Fatalf("object: %v", err)
	}
}

// An in-memory, loopback-only bucket for restore drills. Never use source credentials.
func fakeDestination(t *testing.T) func() int {
	var mu sync.Mutex
	files := map[string][]byte{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Query().Get("list-type") == "2" {
			fmt.Fprint(w, "<ListBucketResult>")
			if len(files) > 0 {
				fmt.Fprint(w, "<Contents><Key>sdms/exists</Key></Contents>")
			}
			fmt.Fprint(w, "</ListBucketResult>")
			return
		}
		file := r.URL.Path
		switch r.Method {
		case "PUT":
			if r.Header.Get("If-None-Match") != "*" {
				t.Error("missing overwrite protection")
			}
			if _, ok := files[file]; ok {
				w.WriteHeader(412)
				return
			}
			data, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			files[file] = data
		case "GET":
			w.Write(files[file])
		default:
			t.Error("unexpected request")
		}
	}))
	t.Cleanup(s.Close)
	configureFakeBucket(t, "RESTORE_", s.URL, "recovery")
	configureFakeBucket(t, "BACKUP_", s.URL, "encrypted")
	t.Setenv("R2_BUCKET", "source")
	t.Setenv("BACKUP_R2_PREFIX", "sdms-backups")
	return func() int { mu.Lock(); defer mu.Unlock(); return len(files) }
}

func TestDestinationSafety(t *testing.T) {
	count := fakeDestination(t)
	m := snapshot{Bucket: "source", Prefix: "sdms/"}
	t.Setenv("RESTORE_R2_BUCKET", "source")
	if _, err := destination("RESTORE_", m.Prefix, m); err == nil {
		t.Fatal("allowed restoring to source")
	}
	b, err := destination("BACKUP_", "sdms-backups", m)
	if err != nil {
		t.Fatal(err)
	}
	const data = "sample ciphertext"
	put := func() error {
		return b.putAndCheck(t.Context(), object{Key: b.prefix + "test.tar.age", Size: int64(len(data)), SHA256: digest([]byte(data))}, strings.NewReader(data))
	}
	if err := put(); err != nil {
		t.Fatal(err)
	}
	if put() == nil || count() != 1 {
		t.Fatal("allowed overwrite")
	}
}

func TestRecoveryDrill(t *testing.T) {
	filename := os.Getenv("SDMS_TEST_BACKUP_PATH")
	if filename == "" {
		t.Skip("set SDMS_TEST_BACKUP_PATH and BACKUP_KEY_FILE for an offline drill")
	}
	key, err := readKey()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	m, err := verify(ctx, filename, key)
	if err != nil {
		t.Fatal(err)
	}
	count := fakeDestination(t)
	if err := restoreObjects(ctx, filename, key, m); err != nil {
		t.Fatal(err)
	}
	if count() != len(m.Objects) {
		t.Fatal("missing restored objects")
	}
	if count() > 0 && restoreObjects(ctx, filename, key, m) == nil {
		t.Fatal("accepted occupied restore prefix")
	}
	if err := upload(ctx, filename, m); err != nil {
		t.Fatal(err)
	}
	if count() != len(m.Objects)+1 {
		t.Fatal("expected one encrypted copy")
	}
}
