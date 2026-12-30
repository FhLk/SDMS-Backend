package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"filippo.io/age"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/jackc/pgx/v5"
)

func (r repository) fetch(ctx context.Context, name, checksum string) ([]byte, error) {
	k := r.prefix + name
	out, err := r.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &r.name, Key: &k})
	if err != nil {
		return nil, r2Error("read backup", err)
	}
	defer out.Body.Close()
	data, err := bounded(out.Body, maxObject+(1<<20))
	if err != nil {
		return nil, err
	}
	if digest(data) != checksum {
		return nil, errors.New("backup ciphertext checksum mismatch")
	}
	return data, nil
}

func (r repository) readIndex(ctx context.Context, id string) (index, error) {
	var idx index
	match := pointName.FindStringSubmatch(id)
	if match == nil {
		return idx, errors.New("invalid snapshot ID")
	}
	raw, err := r.fetch(ctx, "points/"+id, match[2])
	if err != nil {
		return idx, err
	}
	if err = json.Unmarshal(raw, &idx); err != nil {
		return idx, err
	}
	if len(idx.DB) == 0 || len(idx.Sealed) == 0 {
		return idx, errors.New("empty backup index")
	}
	for _, name := range idx.DB {
		if !partName.MatchString(name) {
			return idx, errors.New("invalid database part")
		}
	}
	for _, name := range idx.Files {
		if !blobName.MatchString(name) {
			return idx, errors.New("invalid object reference")
		}
	}
	return idx, nil
}

func (r repository) openPoint(ctx context.Context, id string, key *age.HybridIdentity) (details, error) {
	var d details
	idx, err := r.readIndex(ctx, id)
	if err != nil {
		return d, err
	}
	raw, err := unseal(key, idx.Sealed)
	if err != nil {
		return d, err
	}
	if err = json.Unmarshal(raw, &d); err != nil {
		return d, err
	}
	m := d.Snapshot
	if !slices.Equal(d.Refs.DB, idx.DB) || !slices.Equal(d.Refs.Files, idx.Files) || len(m.Objects) != len(idx.Files) ||
		!schemaName.MatchString(m.Schema) || m.Tables < 1 || m.DumpSize <= 0 || m.Bucket == "" || m.Bucket == r.name ||
		!strings.HasPrefix(id, m.CreatedUTC.UTC().Format(pointTime)+"-") || !strings.HasSuffix(m.Prefix, "/") || !safeKey(strings.TrimSuffix(m.Prefix, "/")) {
		return d, errors.New("cloud manifest does not match index")
	}
	for i, o := range m.Objects {
		if !safeKey(o.Key) || !strings.HasPrefix(o.Key, m.Prefix) || o.Size < 0 || o.Size > maxObject || blobName.FindStringSubmatch(idx.Files[i])[1] != version(o) {
			return d, fmt.Errorf("invalid manifest object %d", i+1)
		}
	}
	return d, nil
}

// A lazy reader bounds memory independently of the total database size.
type dumpReader struct {
	ctx     context.Context
	repo    repository
	key     *age.HybridIdentity
	names   []string
	current *bytes.Reader
}

func (d *dumpReader) Read(p []byte) (int, error) {
	if d.current == nil || d.current.Len() == 0 {
		if len(d.names) == 0 {
			return 0, io.EOF
		}
		name := d.names[0]
		data, err := d.repo.fetch(d.ctx, name, partName.FindStringSubmatch(name)[1])
		if err != nil {
			return 0, err
		}
		plain, err := unseal(d.key, data)
		if err != nil {
			return 0, err
		}
		d.current = bytes.NewReader(plain)
		d.names = d.names[1:]
	}
	return d.current.Read(p)
}

func (r repository) readDB(ctx context.Context, key *age.HybridIdentity, d details, cfg *pgx.ConnConfig) error {
	input := &dumpReader{ctx: ctx, repo: r, key: key, names: d.Refs.DB}
	hash := sha256.New()
	limited := &io.LimitedReader{R: io.TeeReader(input, hash), N: d.Snapshot.DumpSize + 1}
	if err := restoreDB(ctx, cfg, limited); err != nil {
		return err
	}
	if limited.N != 1 || hex.EncodeToString(hash.Sum(nil)) != d.Snapshot.DumpSHA256 {
		return errors.New("database digest or size mismatch")
	}
	return nil
}

func (r repository) readFiles(ctx context.Context, key *age.HybridIdentity, d details, target *bucket) error {
	for i, o := range d.Snapshot.Objects {
		name := d.Refs.Files[i]
		data, err := r.fetch(ctx, name, blobName.FindStringSubmatch(name)[2])
		if err != nil {
			return err
		}
		plain, err := unseal(key, data)
		if err != nil {
			return err
		}
		mime, body, ok := bytes.Cut(plain, []byte{'\n'})
		if !ok || int64(len(body)) != o.Size {
			return fmt.Errorf("invalid backup object %d", i+1)
		}
		if target != nil {
			o.ContentType = string(mime)
			o.SHA256 = digest(body)
			if err := target.putAndCheck(ctx, o, bytes.NewReader(body)); err != nil {
				return fmt.Errorf("restore object %d: %w", i+1, err)
			}
		}
	}
	return nil
}

func (r repository) recover(ctx context.Context, id, action string, key *age.HybridIdentity) error {
	d, err := r.openPoint(ctx, id, key)
	if err != nil {
		return err
	}
	// Check the selected data before touching an empty, explicitly named target.
	if action != "restore-r2" {
		if err = r.readDB(ctx, key, d, nil); err != nil {
			return err
		}
		if action == "restore-db" {
			return restoreDatabase(ctx, d.Snapshot, func(cfg *pgx.ConnConfig) error { return r.readDB(ctx, key, d, cfg) })
		}
	}
	if err = r.readFiles(ctx, key, d, nil); err != nil {
		return err
	}
	if action == "restore-r2" {
		target, err := emptyDestination(ctx, d.Snapshot)
		if err != nil {
			return err
		}
		if err = r.readFiles(ctx, key, d, &target); err != nil {
			return err
		}
	}
	fmt.Printf("%s completed: %d objects\n", action, len(d.Snapshot.Objects))
	return nil
}
