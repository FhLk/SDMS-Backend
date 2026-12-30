package main

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"testing"

	"filippo.io/age"
)

// Synthetic legacy format fixture. No production bucket, key or archives.
func legacyFixture(t *testing.T, key *age.HybridIdentity) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	add := func(name string, payload []byte) {
		t.Helper()
		if err := tw.WriteHeader(&tar.Header{Name: name, Size: int64(len(payload)), Mode: 0600}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(payload); err != nil {
			t.Fatal(err)
		}
	}
	dump := []byte("PGDMP-fixture")
	data := []byte("example document")
	o := object{Key: "sdms/fixture.pdf", Size: int64(len(data)), SHA256: digest(data)}
	m := snapshot{
		Schema: "sdms", Tables: 2, Bucket: "source", Prefix: "sdms/",
		DumpSize: int64(len(dump)), DumpSHA256: digest(dump), Objects: []object{o},
	}
	manifest, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	add("database.dump", dump)
	add("r2/"+o.Key, data)
	add("manifest.json", manifest)
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := seal(key.Recipient(), buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestCloudLegacyCleanup(t *testing.T) {
	s, _, _, _, key := cloudFixture(t)
	ctx := t.Context()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const name = "sdms-test.tar.age"
	const cloudName = "archives/sdms-backups/" + name
	data := legacyFixture(t, key)
	for _, file := range []string{name, "keep.tar.age", "backup.agekey"} {
		if err := root.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(r io.Reader) error {
		value, err := io.ReadAll(r)
		if err != nil || string(value) != "PGDMP-fixture" {
			return errors.New("invalid dump fixture")
		}
		return nil
	}
	for _, invalid := range []string{"../sdms-test.tar.age", "nested/test.tar.age", "backup.agekey", "x:foo.tar.age", "r2:test.tar.age", "..\\test.tar.age"} {
		if checkAndRemove(ctx, root, invalid, key, true, check) == nil {
			t.Fatalf("allowed unsafe target %q", invalid)
		}
	}
	for _, bad := range [][]byte{nil, data[:len(data)-1], legacyFixture(t, key)} {
		if bad != nil {
			s.files[cloudName] = bad
		}
		if checkAndRemove(ctx, root, name, key, true, check) == nil {
			t.Fatal("accepted missing, incomplete or different ciphertext")
		}
		if _, err := root.Stat(name); err != nil {
			t.Fatal("local copy was removed on failure")
		}
	}
	s.files[cloudName] = data
	s.files["archives/sdms-backups/v2/ignored.tar.age"] = data
	names, err := legacyArchives(ctx)
	if err != nil || len(names) != 1 || names[0] != "r2:"+name {
		t.Fatalf("unexpected archive listing: %v, %v", names, err)
	}
	if checkAndRemove(ctx, root, name, key, true, func(io.Reader) error { return errors.New("bad dump") }) == nil {
		t.Fatal("accepted unreadable database")
	}
	if err := checkAndRemove(ctx, root, name, key, false, check); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Stat(name); err != nil {
		t.Fatal("preview removed the file")
	}
	if err := checkAndRemove(ctx, root, name, key, true, check); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Stat(name); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("verified local copy not removed")
	}
	for _, keep := range []string{"keep.tar.age", "backup.agekey"} {
		if _, err := root.Stat(keep); err != nil {
			t.Fatalf("removed unrelated file %q", keep)
		}
	}
	if !bytes.Equal(s.files[cloudName], data) {
		t.Fatal("cloud archive changed")
	}
	if err := restoreObjects(ctx, "r2:"+name, key, snapshot{Bucket: "source", Prefix: "sdms/", Objects: []object{{Key: "sdms/fixture.pdf", Size: 16, SHA256: digest([]byte("example document"))}}}); err != nil {
		t.Fatal(err)
	}
	if string(s.files["recovery/sdms/fixture.pdf"]) != "example document" {
		t.Fatal("could not restore straight from R2 after cleanup")
	}
}
