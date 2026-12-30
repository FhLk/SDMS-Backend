package main

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"filippo.io/age"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

func keyPath() (string, error) {
	if path := setting("BACKUP_KEY_FILE", ""); path != "" {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", errors.New("no user home; set BACKUP_KEY_FILE")
	}
	return filepath.Join(home, ".sdms", "backup.agekey"), nil
}

func readKey() (*age.HybridIdentity, error) {
	if raw := setting("BACKUP_AGE_IDENTITY", ""); raw != "" {
		key, err := age.ParseHybridIdentity(raw)
		if err != nil {
			return nil, errors.New("invalid recovery identity")
		}
		return key, nil
	}
	filename, err := keyPath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filename)
	if err != nil {
		return nil, fmt.Errorf("provide the original BACKUP_KEY_FILE or BACKUP_AGE_IDENTITY: %w", err)
	}
	key, err := age.ParseHybridIdentity(strings.TrimSpace(string(data)))
	if err != nil {
		return nil, errors.New("invalid backup key")
	}
	return key, nil
}

func archiveName(name string) bool {
	return safeKey(name) && !strings.ContainsAny(name, "/:") && strings.HasSuffix(name, ".tar.age") && name != ".tar.age"
}

// Limit the listing to the legacy prefix, skipping the v2 repository tree.
func legacyArchives(ctx context.Context) ([]string, error) {
	b, err := destination("BACKUP_", setting("BACKUP_R2_PREFIX", "sdms-backups"), snapshot{})
	if err != nil {
		return nil, err
	}
	pages := s3.NewListObjectsV2Paginator(b.client, &s3.ListObjectsV2Input{
		Bucket: &b.name, Prefix: &b.prefix, Delimiter: aws.String("/"),
	})
	var names []string
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, r2Error("list legacy archives", err)
		}
		for _, item := range page.Contents {
			if name, ok := strings.CutPrefix(aws.ToString(item.Key), b.prefix); ok && archiveName(name) {
				names = append(names, "r2:"+name)
			}
		}
	}
	slices.Sort(names)
	return names, nil
}

// Legacy archives may be streamed directly from the dedicated backup bucket.
// Only allow a single archive name within the configured prefix.
func openArchive(ctx context.Context, filename string) (io.ReadCloser, error) {
	name, remote := strings.CutPrefix(filename, "r2:")
	if !remote {
		return os.Open(filename)
	}
	if !archiveName(name) {
		return nil, errors.New("expected r2:<archive-name>.tar.age")
	}
	b, err := destination("BACKUP_", setting("BACKUP_R2_PREFIX", "sdms-backups"), snapshot{})
	if err != nil {
		return nil, err
	}
	k := b.prefix + name
	result, err := b.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &b.name, Key: &k})
	if err != nil {
		return nil, r2Error("read encrypted legacy archive", err)
	}
	return result.Body, nil
}

func decrypted(ctx context.Context, filename string, key *age.HybridIdentity, read func(io.Reader) error) error {
	f, err := openArchive(ctx, filename)
	if err != nil {
		return err
	}
	defer f.Close()
	return decryptStream(f, key, read)
}

func decryptStream(src io.Reader, key *age.HybridIdentity, read func(io.Reader) error) error {
	r, err := age.Decrypt(src, key)
	if err != nil {
		return err
	}
	if err := read(r); err != nil {
		return err
	}
	// A tar reader stops at the end marker. Read the age stream all the way
	// to authenticated EOF, including any final chunk after the tar marker.
	n, err := io.Copy(io.Discard, r)
	if err != nil {
		return err
	}
	if n != 0 {
		return errors.New("unexpected data after archive")
	}
	return nil
}

func verify(ctx context.Context, filename string, key *age.HybridIdentity) (snapshot, error) {
	var m snapshot
	err := decrypted(ctx, filename, key, func(r io.Reader) error {
		return validateTar(r, &m, func(dump io.Reader) error { return restoreDB(ctx, nil, dump) })
	})
	if err != nil {
		return snapshot{}, err
	}
	fmt.Printf("Verified %s: PostgreSQL %d tables=%d R2 objects=%d\n", m.CreatedUTC.Format(time.RFC3339), m.ServerVersion, m.Tables, len(m.Objects))
	return m, nil
}

func validateTar(r io.Reader, m *snapshot, checkDump func(io.Reader) error) error {
	tr := tar.NewReader(r)
	hdr, err := tr.Next()
	if err != nil || hdr.Typeflag != tar.TypeReg || hdr.Name != "database.dump" || hdr.Size <= 0 {
		return errors.New("missing database dump")
	}
	dumpSize := hdr.Size
	digest := sha256.New()
	if err = checkDump(io.TeeReader(tr, digest)); err != nil {
		return err
	}
	if n, err := io.Copy(io.Discard, tr); err != nil || n != 0 {
		return errors.New("incomplete database validation")
	}
	var objects []object
	seen := map[string]bool{}
	for {
		h, err := tr.Next()
		if err != nil {
			return fmt.Errorf("missing manifest or invalid archive: %w", err)
		}
		if h.Typeflag != tar.TypeReg {
			return errors.New("unexpected tar entry")
		}
		if h.Name == "manifest.json" {
			if h.Size > 64<<20 {
				return errors.New("manifest exceeds 64 MiB")
			}
			dec := json.NewDecoder(tr)
			if err := dec.Decode(m); err != nil {
				return err
			}
			if dec.Decode(new(any)) != io.EOF {
				return errors.New("trailing manifest data")
			}
			if _, err := tr.Next(); err != io.EOF {
				return errors.New("unexpected archive entry")
			}
			break
		}
		k, ok := strings.CutPrefix(h.Name, "r2/")
		if !ok || !safeKey(k) || seen[k] {
			return errors.New("unexpected or repeated R2 key")
		}
		seen[k] = true
		hash := sha256.New()
		if _, err := io.Copy(hash, tr); err != nil {
			return err
		}
		objects = append(objects, object{Key: k, Size: h.Size, SHA256: hex.EncodeToString(hash.Sum(nil))})
	}
	if !schemaName.MatchString(m.Schema) || m.Tables < 1 || m.Bucket == "" || !strings.HasSuffix(m.Prefix, "/") || !safeKey(strings.TrimSuffix(m.Prefix, "/")) ||
		len(objects) != len(m.Objects) || m.DumpSize != dumpSize || m.DumpSHA256 != hex.EncodeToString(digest.Sum(nil)) {
		return errors.New("invalid manifest or database checksum")
	}
	for i, o := range m.Objects {
		got := objects[i]
		if !strings.HasPrefix(o.Key, m.Prefix) || o.Key != got.Key || o.Size != got.Size || o.SHA256 != got.SHA256 {
			return fmt.Errorf("R2 size, key or checksum mismatch at object %d", i+1)
		}
	}
	return nil
}
