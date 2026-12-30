package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"filippo.io/age"
)

type testCloud struct {
	sync.Mutex
	files      map[string][]byte
	readSource int
	fail       bool
}

func (s *testCloud) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.Lock()
	defer s.Unlock()
	name := strings.TrimPrefix(r.URL.Path, "/")
	if r.URL.Query().Get("list-type") == "2" {
		base := strings.Split(name, "/")[0] + "/"
		fmt.Fprint(w, "<ListBucketResult><IsTruncated>false</IsTruncated>")
		for k, data := range s.files {
			if strings.HasPrefix(k, base+r.URL.Query().Get("prefix")) {
				fmt.Fprintf(w, `<Contents><Key>%s</Key><Size>%d</Size><ETag>"%s"</ETag><LastModified>2024-01-01T00:00:00Z</LastModified></Contents>`, strings.TrimPrefix(k, base), len(data), digest(data))
			}
		}
		fmt.Fprint(w, "</ListBucketResult>")
		return
	}
	body, found := s.files[name]
	switch r.Method {
	case "GET":
		if !found {
			w.WriteHeader(404)
			return
		}
		if strings.HasPrefix(name, "source/") {
			if s.fail || r.Header.Get("If-Match") != "\""+digest(body)+"\"" {
				w.WriteHeader(412)
				return
			}
			s.readSource++
		}
		w.Header().Set("Content-Type", "application/pdf")
		w.Write(body)
	case "PUT":
		if found || r.Header.Get("If-None-Match") != "*" || strings.HasPrefix(name, "source/") {
			w.WriteHeader(412)
			return
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(400)
			return
		}
		s.files[name] = raw
	case "DELETE":
		if !strings.HasPrefix(name, "archives/sdms-backups/v2/") {
			w.WriteHeader(403)
			return
		}
		delete(s.files, name)
		w.WriteHeader(204)
	default:
		w.WriteHeader(400)
	}
}

func cloudFixture(t *testing.T) (*testCloud, bucket, repository, snapshot, *age.HybridIdentity) {
	t.Helper()
	server := &testCloud{files: map[string][]byte{"source/sdms/demo.pdf": []byte("first")}}
	listener := httptest.NewServer(server)
	t.Cleanup(listener.Close)
	configureFakeBucket(t, "", listener.URL, "source")
	configureFakeBucket(t, "BACKUP_", listener.URL, "archives")
	configureFakeBucket(t, "RESTORE_", listener.URL, "recovery")
	t.Setenv("BACKUP_R2_ACCESS_KEY_ID", "backup")
	t.Setenv("BACKUP_R2_PREFIX", "sdms-backups")
	t.Setenv("DB_SCHEMA", "sdms")
	t.Setenv("R2_PREFIX", "sdms")
	key, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("BACKUP_AGE_RECIPIENT", key.Recipient().String())
	t.Setenv("BACKUP_KEY_FILE", "missing-key")
	t.Setenv("BACKUP_AGE_IDENTITY", "")
	src, err := openBucket("", "sdms")
	if err != nil {
		t.Fatal(err)
	}
	m := snapshot{Schema: "sdms", Bucket: "source", Prefix: "sdms/", CreatedUTC: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), Tables: 2, DumpSize: 10}
	repo, err := newRepository(m, key.Recipient())
	if err != nil {
		t.Fatal(err)
	}
	return server, src, repo, m, key
}

func TestIncrementalCloud(t *testing.T) {
	s, src, r, m, key := cloudFixture(t)
	ctx := t.Context()
	first := m.CreatedUTC
	take := func(day int) string {
		t.Helper()
		m.CreatedUTC = first.Add(time.Duration(day) * 24 * time.Hour)
		items, err := src.inventory(ctx, false)
		if err != nil {
			t.Fatal(err)
		}
		m.Objects = items
		w := dumpStream{ctx: ctx, repo: r}
		if _, err = w.Write([]byte("PGDMP-demo")); err != nil {
			t.Fatal(err)
		}
		if err = w.flush(); err != nil {
			t.Fatal(err)
		}
		if err = r.publish(ctx, src, m, w.parts); err != nil {
			t.Fatal(err)
		}
		points, err := r.points(ctx)
		if err != nil || len(points) == 0 {
			t.Fatal(err)
		}
		return points[len(points)-1]
	}
	start := take(0)
	previous := take(1)
	if s.readSource != 1 {
		t.Fatal("unchanged object downloaded again")
	}
	s.files["source/sdms/demo.pdf"] = []byte("other")
	current := take(2)
	if s.readSource != 2 {
		t.Fatal("same-size changed object not backed up")
	}
	old, err := r.openPoint(ctx, previous, key)
	if err != nil {
		t.Fatal(err)
	}
	latest, err := r.openPoint(ctx, current, key)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Equal(latest.Refs.Files, old.Refs.Files) || slices.Equal(latest.Refs.DB, old.Refs.DB) {
		t.Fatal("version or full db missing")
	}
	if err := r.recover(ctx, previous, "restore-r2", key); err != nil {
		t.Fatal(err)
	}
	if string(s.files["recovery/sdms/demo.pdf"]) != "first" {
		t.Fatal("wrong file version")
	}
	delete(s.files, "source/sdms/demo.pdf")
	removed := take(3)
	empty, err := r.openPoint(ctx, removed, key)
	if err != nil || len(empty.Refs.Files) > 0 {
		t.Fatal("deleted object leaked into later snapshot")
	}
	take(31)
	now := first.Add(31*24*time.Hour + time.Hour)
	if err = r.prune(ctx, now, false); err != nil {
		t.Fatal(err)
	}
	if _, err = r.openPoint(ctx, start, key); err != nil {
		t.Fatal("preview modified backups")
	}
	if err = r.prune(ctx, now, true); err != nil {
		t.Fatal(err)
	}
	if _, err = r.openPoint(ctx, start, key); err == nil {
		t.Fatal("expired point survived")
	}
	if err = r.readFiles(ctx, key, old, nil); err != nil {
		t.Fatal("shared object removed", err)
	}
	if err = r.readFiles(ctx, key, latest, nil); err != nil {
		t.Fatal("deleted too early", err)
	}
	if err = r.prune(ctx, first.Add(35*24*time.Hour), true); err != nil {
		t.Fatal(err)
	}
	if err = r.readFiles(ctx, key, latest, nil); err == nil {
		t.Fatal("unreferenced blob retained after grace period")
	}
	for k, v := range s.files {
		if strings.HasPrefix(k, "archives/") && (bytes.Contains(v, []byte("demo.pdf")) || bytes.Contains(v, []byte("PGDMP-demo"))) {
			t.Fatal("plaintext in bucket")
		}
	}
}

func TestFailedBackupIsNotPublished(t *testing.T) {
	s, src, r, m, _ := cloudFixture(t)
	s.fail = true
	var err error
	m.Objects, err = src.inventory(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.publish(t.Context(), src, m, []string{"unused"}); err == nil {
		t.Fatal("ignored source change")
	}
	points, err := r.points(t.Context())
	if err != nil || len(points) != 0 {
		t.Fatal("failed snapshot became visible")
	}
	t.Setenv("BACKUP_R2_BUCKET", "")
	if err = run(t.Context(), []string{"create"}); err == nil || !strings.Contains(err.Error(), "BACKUP_R2_BUCKET") {
		t.Fatalf("missing destination: %v", err)
	}
	t.Setenv("BACKUP_R2_BUCKET", "source")
	if err = run(t.Context(), []string{"create"}); err == nil || !strings.Contains(err.Error(), "separate bucket") {
		t.Fatalf("same destination: %v", err)
	}
}

func TestCloudPostgresRoundTrip(t *testing.T) {
	dsn := os.Getenv("SDMS_TEST_BACKUP_DB")
	if dsn == "" {
		t.Skip("set SDMS_TEST_BACKUP_DB and SDMS_TEST_BACKUP_RESTORE_DB for a disposable PostgreSQL pair")
	}
	target := os.Getenv("SDMS_TEST_BACKUP_RESTORE_DB")
	for _, url := range []string{dsn, target} {
		cfg, err := databaseConfig(url)
		if err != nil || !local(cfg.Host) {
			t.Fatal("local temporary PostgreSQL required")
		}
	}
	s, _, repo, _, key := cloudFixture(t)
	ctx := t.Context()
	t.Setenv("BACKUP_DATABASE_URL", dsn)
	t.Setenv("RESTORE_DATABASE_URL", target)
	for i := 0; i < 2; i++ {
		if err := run(ctx, []string{"create"}); err != nil {
			t.Fatal(err)
		}
	}
	ids, err := repo.points(ctx)
	if err != nil || len(ids) != 2 || s.readSource != 1 {
		t.Fatalf("points %d, downloads %d, %v", len(ids), s.readSource, err)
	}
	t.Setenv("BACKUP_AGE_IDENTITY", key.String())
	for _, action := range []string{"verify", "restore-r2", "restore-db"} {
		if err := run(ctx, []string{action, ids[1]}); err != nil {
			t.Fatal(action, err)
		}
	}
	if err := run(ctx, []string{"restore-db", ids[1]}); err == nil {
		t.Fatal("allowed DB overwrite")
	}
	if err := run(ctx, []string{"restore-r2", ids[1]}); err == nil {
		t.Fatal("allowed R2 overwrite")
	}
	idx, err := repo.readIndex(ctx, ids[1])
	if err != nil {
		t.Fatal(err)
	}
	path := "archives/" + repo.prefix + idx.Files[0]
	s.files[path][0] ^= 1
	if err := run(ctx, []string{"verify", ids[1]}); err == nil {
		t.Fatal("accepted corrupt cloud object")
	}
}
