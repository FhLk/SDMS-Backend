package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"filippo.io/age"
)

// Cleanup is never called by create, upload, prune, or the scheduled job.
// Only a named, regular file directly in backups/ is eligible.
func cleanupLocal(ctx context.Context, name string, key *age.HybridIdentity, apply bool) error {
	if apply {
		if endpoint := setting("BACKUP_R2_ENDPOINT", ""); endpoint != "" {
			u, err := url.Parse(endpoint)
			if err != nil || u.Scheme != "https" || !strings.HasSuffix(u.Hostname(), ".r2.cloudflarestorage.com") {
				return errors.New("local cleanup requires a Cloudflare R2 endpoint")
			}
		}
	}
	dir, err := os.Lstat("backups")
	if err != nil || !dir.IsDir() || dir.Mode()&os.ModeSymlink != 0 {
		return errors.New("expected a real backups directory")
	}
	root, err := os.OpenRoot("backups")
	if err != nil {
		return err
	}
	defer root.Close()
	return checkAndRemove(ctx, root, name, key, apply, func(r io.Reader) error {
		return restoreDB(ctx, nil, r)
	})
}

func checkAndRemove(ctx context.Context, root *os.Root, name string, key *age.HybridIdentity, apply bool, checkDump func(io.Reader) error) error {
	if !filepath.IsLocal(name) || !archiveName(name) {
		return errors.New("provide just the .tar.age filename inside backups/")
	}
	before, err := root.Lstat(name)
	if err != nil || !before.Mode().IsRegular() {
		return errors.New("missing archive or not a regular file")
	}
	remote, err := openArchive(ctx, "r2:"+name)
	if err != nil {
		return err
	}
	defer remote.Close()
	// Validate and hash the same GET, including the final authenticated age chunk.
	cloudHash := sha256.New()
	var m snapshot
	if err := decryptStream(io.TeeReader(remote, cloudHash), key, func(r io.Reader) error {
		return validateTar(r, &m, checkDump)
	}); err != nil {
		return fmt.Errorf("cloud verification failed; local file retained: %w", err)
	}
	if m.Bucket == setting("BACKUP_R2_BUCKET", "") {
		return errors.New("cloud copy is in the source bucket")
	}

	local, err := root.Open(name)
	if err != nil {
		return err
	}
	localHash := sha256.New()
	size, readErr := io.Copy(localHash, local)
	if err := errors.Join(readErr, local.Close()); err != nil {
		return err
	}
	if size != before.Size() || !bytes.Equal(localHash.Sum(nil), cloudHash.Sum(nil)) {
		return errors.New("cloud ciphertext differs; local file retained")
	}
	after, err := root.Lstat(name)
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) ||
		before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return errors.New("archive changed during verification; local file retained")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !apply {
		fmt.Printf("Cloud copy verified. Preview only, kept backups/%s\n", name)
		return nil
	}
	if err := root.Remove(name); err != nil {
		return err
	}
	fmt.Printf("Cloud copy verified. Removed only backups/%s\n", name)
	return nil
}
