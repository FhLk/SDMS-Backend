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
	"regexp"
	"strings"
	"time"

	"filippo.io/age"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/jackc/pgx/v5"
)

const (
	maxObject = 64 << 20 // SDMS accepts uploads up to 50 MiB.
	dbPart    = 16 << 20
	pointTime = "20060102T150405.000000000Z"
)

var (
	pointName = regexp.MustCompile(`^([0-9]{8}T[0-9]{6}\.[0-9]{9}Z)-([a-f0-9]{64})\.json$`)
	blobName  = regexp.MustCompile(`^objects/([a-f0-9]{64})-([a-f0-9]{64})\.age$`)
	partName  = regexp.MustCompile(`^db/([a-f0-9]{64})\.age$`)
)

// Public references allow retention without giving the scheduled job the recovery
// key. All original object keys and application metadata are inside Sealed.
type references struct {
	DB    []string
	Files []string
}
type index struct {
	references
	Sealed []byte
}
type details struct {
	Snapshot snapshot
	Refs     references
}
type repository struct {
	bucket
	recipient *age.HybridRecipient
}

func digest(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }
func version(o object) string {
	return digest([]byte(fmt.Sprintf("%s\x00%s\x00%d\x00%s", o.Key, o.ETag, o.Size, o.Modified.UTC().Format(time.RFC3339Nano))))
}

func newRepository(m snapshot, recipient *age.HybridRecipient) (repository, error) {
	b, err := destination("BACKUP_", setting("BACKUP_R2_PREFIX", "sdms-backups"), m)
	if err != nil {
		return repository{}, err
	}
	if m.Bucket == "" || !safeKey(strings.TrimSuffix(m.Prefix, "/")) || !schemaName.MatchString(m.Schema) {
		return repository{}, errors.New("invalid source settings")
	}
	// Key rotation and different source schemas never share a retention namespace.
	b.prefix += "v2/" + digest([]byte(strings.Join([]string{recipient.String(), m.Schema, m.Bucket, m.Prefix}, "\x00"))) + "/"
	return repository{b, recipient}, nil
}

func seal(recipient *age.HybridRecipient, plaintext []byte) ([]byte, error) {
	var out bytes.Buffer
	w, err := age.Encrypt(&out, recipient)
	if err != nil {
		return nil, err
	}
	if _, err = w.Write(plaintext); err != nil {
		return nil, err
	}
	if err = w.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func bounded(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("data exceeds backup memory limit")
	}
	return data, nil
}

func unseal(key *age.HybridIdentity, data []byte) ([]byte, error) {
	r, err := age.Decrypt(bytes.NewReader(data), key)
	if err != nil {
		return nil, err
	}
	return bounded(r, maxObject+8192)
}

func (b bucket) getVersion(ctx context.Context, o *object) ([]byte, error) {
	if o.Size > maxObject {
		return nil, errors.New("object exceeds 64 MiB")
	}
	result, err := b.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &b.name, Key: &o.Key, IfMatch: &o.ETag})
	if err != nil {
		return nil, r2Error("read version from source", err)
	}
	defer result.Body.Close()
	if result.ContentType != nil {
		o.ContentType = *result.ContentType
	}
	if len(o.ContentType) > 4096 || strings.ContainsAny(o.ContentType, "\r\n") {
		return nil, errors.New("invalid content type")
	}
	body, err := bounded(result.Body, o.Size)
	if err != nil || int64(len(body)) != o.Size {
		return nil, errors.New("source length changed during backup")
	}
	return body, nil
}

func (r repository) save(ctx context.Context, name string, data []byte) error {
	if len(data) > maxObject+(1<<20) {
		return errors.New("repository entry too large")
	}
	return r.putAndCheck(ctx, object{Key: r.prefix + name, Size: int64(len(data)), SHA256: digest(data), ContentType: "application/octet-stream"}, bytes.NewReader(data))
}

// Split pg_dump stdout in RAM. Each part is encrypted and checked at its
// destination before the final restore point is published.
type dumpStream struct {
	ctx   context.Context
	repo  repository
	parts []string
	buf   []byte
}

func (s *dumpStream) Write(p []byte) (int, error) {
	total := len(p)
	for len(p) > 0 {
		n := min(len(p), dbPart-len(s.buf))
		s.buf = append(s.buf, p[:n]...)
		p = p[n:]
		if len(s.buf) == dbPart {
			if err := s.flush(); err != nil {
				return total - len(p), err
			}
		}
	}
	return total, nil
}
func (s *dumpStream) flush() error {
	if len(s.buf) == 0 {
		return nil
	}
	if len(s.parts) == 0 && !bytes.HasPrefix(s.buf, []byte("PGDMP")) {
		return errors.New("expected custom PostgreSQL dump")
	}
	data, err := seal(s.repo.recipient, s.buf)
	if err != nil {
		return err
	}
	name := "db/" + digest(data) + ".age"
	if err = s.repo.save(s.ctx, name, data); err != nil {
		return err
	}
	s.parts = append(s.parts, name)
	s.buf = s.buf[:0]
	return nil
}

func (r repository) create(ctx context.Context, src bucket, m snapshot) error {
	if src.name == r.name {
		return errors.New("refusing to back up into source")
	}
	stream := dumpStream{ctx: ctx, repo: r}
	hash := sha256.New()
	refs, err := inspect(ctx, &m, func(cfg *pgx.ConnConfig, id string) error {
		return dumpDB(ctx, cfg, id, m.Schema, io.MultiWriter(hash, &stream))
	})
	if err != nil {
		return err
	}
	m.DumpSize = int64(len(stream.parts))*dbPart + int64(len(stream.buf))
	if m.DumpSize == 0 {
		return errors.New("empty dump")
	}
	m.DumpSHA256 = hex.EncodeToString(hash.Sum(nil))
	if err = stream.flush(); err != nil {
		return err
	}
	m.Objects, err = src.inventory(ctx, false)
	if err != nil {
		return err
	}
	if err = checkInventory(m.Objects, refs); err != nil {
		return err
	}
	return r.publish(ctx, src, m, stream.parts)
}

func (r repository) publish(ctx context.Context, src bucket, m snapshot, parts []string) error {
	folder := r.bucket
	folder.prefix += "objects/"
	existing, err := folder.inventory(ctx, false)
	if err != nil {
		return err
	}
	versions := map[string]string{}
	for _, o := range existing {
		name := strings.TrimPrefix(o.Key, r.prefix)
		if match := blobName.FindStringSubmatch(name); match != nil && o.Size > 0 {
			versions[match[1]] = name
		}
	}
	idx := index{references: references{DB: parts}}
	added := 0
	for i, o := range m.Objects {
		id := version(o)
		name := versions[id]
		if name == "" {
			body, err := src.getVersion(ctx, &o)
			if err != nil {
				return fmt.Errorf("source object %d: %w", i+1, err)
			}
			data, err := seal(r.recipient, append([]byte(o.ContentType+"\n"), body...))
			if err != nil {
				return err
			}
			name = "objects/" + id + "-" + digest(data) + ".age"
			if err := r.save(ctx, name, data); err != nil {
				return err
			}
			added++
		}
		idx.Files = append(idx.Files, name)
	}
	raw, err := json.Marshal(details{Snapshot: m, Refs: idx.references})
	if err != nil {
		return err
	}
	if len(raw) > maxObject {
		return errors.New("snapshot manifest too large")
	}
	idx.Sealed, err = seal(r.recipient, raw)
	if err != nil {
		return err
	}
	record, err := json.Marshal(idx)
	if err != nil {
		return err
	}
	id := m.CreatedUTC.UTC().Format(pointTime) + "-" + digest(record) + ".json"
	if err = r.save(ctx, "points/"+id, record); err != nil {
		return err
	}
	fmt.Printf("Published %s: full DB, R2 added=%d reused=%d\n", id, added, len(m.Objects)-added)
	return nil
}
