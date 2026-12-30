package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func setting(name, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return fallback
}

func local(host string) bool {
	return host == "localhost" || net.ParseIP(host).IsLoopback()
}

// Never include the raw connection string (or a parse error containing it) in logs.
func databaseConfig(dsn string) (*pgx.ConnConfig, error) {
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Hostname() == "" || u.User.Username() == "" {
		return nil, errors.New("a PostgreSQL connection URL is required")
	}
	q := u.Query()
	q.Del("search_path")
	q.Del("TimeZone")
	q.Del("timezone")
	for k := range q {
		switch k {
		case "sslmode", "sslrootcert", "connect_timeout", "application_name":
		default:
			return nil, errors.New("unsupported PostgreSQL URL option, use a dedicated backup URL")
		}
	}
	if !local(u.Hostname()) {
		switch q.Get("sslmode") {
		case "require", "verify-ca", "verify-full":
		default:
			return nil, errors.New("remote PostgreSQL requires sslmode=require or verify-ca/verify-full")
		}
	}
	if u.Port() == "6543" {
		return nil, errors.New("use a direct or session connection, not the transaction pooler")
	}
	u.RawQuery = q.Encode()
	cfg, err := pgx.ParseConfig(u.String())
	if err != nil || strings.ContainsAny(cfg.Password, "\r\n") {
		return nil, errors.New("invalid PostgreSQL connection options")
	}
	cfg.ConnectTimeout = 15 * time.Second
	return cfg, nil
}

func dbError(stage string, err error) error {
	var e *pgconn.PgError
	if errors.As(err, &e) {
		return fmt.Errorf("%s: PostgreSQL %s", stage, e.Code)
	}
	var n *net.OpError
	if errors.As(err, &n) {
		return fmt.Errorf("%s: network %s failed", stage, n.Op)
	}
	return fmt.Errorf("%s failed, check connection settings and permissions", stage)
}

type bucket struct {
	client *s3.Client
	name   string
	prefix string
}

func openBucket(env string, prefix string) (bucket, error) {
	get := func(key string) string { return setting(env+"R2_"+key, "") }
	endpoint := get("ENDPOINT")
	if endpoint == "" && get("ACCOUNT_ID") != "" {
		endpoint = "https://" + get("ACCOUNT_ID") + ".r2.cloudflarestorage.com"
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && !(u.Scheme == "http" && local(u.Hostname()))) {
		return bucket{}, fmt.Errorf("check %sR2_ACCOUNT_ID or HTTPS endpoint", env)
	}
	if get("BUCKET") == "" || get("ACCESS_KEY_ID") == "" || get("SECRET_ACCESS_KEY") == "" {
		return bucket{}, fmt.Errorf("missing %sR2_BUCKET or credentials", env)
	}
	prefix = strings.Trim(prefix, "/")
	if !safeKey(prefix) {
		return bucket{}, errors.New("expected a non-empty, safe R2 prefix")
	}
	client := s3.New(s3.Options{
		BaseEndpoint: aws.String(endpoint), Region: "auto", UsePathStyle: true,
		Credentials:                credentials.NewStaticCredentialsProvider(get("ACCESS_KEY_ID"), get("SECRET_ACCESS_KEY"), get("SESSION_TOKEN")),
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	})
	return bucket{client, get("BUCKET"), prefix + "/"}, nil
}

func safeKey(key string) bool {
	return key != "" && key != "." && key != ".." && !strings.HasPrefix(key, "../") && !strings.HasPrefix(key, "/") &&
		!strings.ContainsAny(key, "\\\x00\r\n") && path.Clean(key) == key
}

func r2Error(stage string, err error) error {
	var e interface{ ErrorCode() string }
	if errors.As(err, &e) {
		return fmt.Errorf("%s: R2 %s", stage, e.ErrorCode())
	}
	return fmt.Errorf("%s failed, check R2 settings and connectivity", stage)
}

type object struct {
	Key         string
	Size        int64
	ETag        string
	Modified    time.Time
	ContentType string
	SHA256      string
}

func (b bucket) inventory(ctx context.Context, checkWholeBucket bool) ([]object, error) {
	var items []object
	input := &s3.ListObjectsV2Input{Bucket: &b.name, Prefix: &b.prefix}
	if checkWholeBucket {
		input.Prefix = nil
	}
	outside := 0
	pages := s3.NewListObjectsV2Paginator(b.client, input)
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, r2Error("list objects", err)
		}
		for _, o := range page.Contents {
			key := aws.ToString(o.Key)
			if checkWholeBucket && !strings.HasPrefix(key, b.prefix) {
				outside++
				continue
			}
			if !strings.HasPrefix(key, b.prefix) || !safeKey(key) || o.Size == nil || *o.Size < 0 || aws.ToString(o.ETag) == "" {
				return nil, errors.New("invalid R2 object or prefix in listing")
			}
			items = append(items, object{Key: key, Size: *o.Size, ETag: *o.ETag, Modified: aws.ToTime(o.LastModified).UTC()})
		}
	}
	if checkWholeBucket {
		fmt.Printf("R2 outside selected prefix (excluded)=%d\n", outside)
	}
	return items, nil
}

type snapshot struct {
	Schema        string
	Bucket        string
	Prefix        string
	CreatedUTC    time.Time
	ServerVersion int
	Tables        int
	References    int
	DumpSize      int64
	DumpSHA256    string
	Objects       []object
}

var schemaName = regexp.MustCompile("^[a-z_][a-z0-9_]{0,62}$")

// The application references and pg_dump must see exactly the same database state.
func inspect(ctx context.Context, m *snapshot, dump func(*pgx.ConnConfig, string) error) (map[string]int64, error) {
	cfg, err := databaseConfig(setting("BACKUP_DATABASE_URL", os.Getenv("DATABASE_URL")))
	if err != nil {
		return nil, err
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, dbError("connect to database", err)
	}
	defer conn.Close(ctx)
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, dbError("begin read-only snapshot", err)
	}
	defer tx.Rollback(ctx)
	var id string
	err = tx.QueryRow(ctx, "SELECT pg_export_snapshot(), current_setting('server_version_num')::int / 10000, (SELECT count(*) FROM pg_tables WHERE schemaname=$1)", m.Schema).Scan(&id, &m.ServerVersion, &m.Tables)
	if err != nil {
		return nil, dbError("export snapshot", err)
	}
	if m.Tables == 0 {
		return nil, errors.New("no tables found in the requested schema")
	}
	schema := pgx.Identifier{m.Schema}.Sanitize()
	if dump == nil && m.Schema != "public" {
		var other int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM pg_tables WHERE schemaname='public'").Scan(&other); err != nil {
			return nil, dbError("count public tables", err)
		}
		fmt.Printf("Tables in public schema (excluded)=%d\n", other)
	}
	var accounts, files, trashed int64
	if err := tx.QueryRow(ctx, "SELECT (SELECT count(*) FROM "+schema+".accounts),count(*),count(*) FILTER(WHERE status='trashed') FROM "+schema+".files").Scan(&accounts, &files, &trashed); err != nil {
		return nil, dbError("count application records", err)
	}
	fmt.Printf("Records: accounts=%d files=%d trashed=%d\n", accounts, files, trashed)
	rows, err := tx.Query(ctx, "SELECT object_key,size_bytes FROM "+schema+".files WHERE status <> 'trashed' UNION ALL SELECT avatar_key,0 FROM "+schema+".accounts WHERE avatar_key <> ''")
	if err != nil {
		return nil, dbError("read file and avatar references", err)
	}
	refs := make(map[string]int64)
	for rows.Next() {
		var k string
		var size int64
		if err := rows.Scan(&k, &size); err != nil {
			return nil, dbError("scan file references", err)
		}
		if old := refs[k]; old > 0 && size > 0 && old != size {
			return nil, errors.New("inconsistent sizes for the same object in database")
		}
		refs[k] = max(size, refs[k])
	}
	if err := rows.Err(); err != nil {
		return nil, dbError("read file references", err)
	}
	m.References = len(refs)
	fmt.Printf("PostgreSQL %d: schema=%s tables=%d live object references=%d\n", m.ServerVersion, m.Schema, m.Tables, m.References)
	if dump != nil {
		if err := dump(cfg, id); err != nil {
			return nil, err
		}
	}
	return refs, nil
}

func checkInventory(items []object, refs map[string]int64) error {
	seen := map[string]bool{}
	var total int64
	var matched, wrong int
	for _, o := range items {
		if seen[o.Key] {
			return errors.New("duplicate R2 key, retry the snapshot")
		}
		seen[o.Key] = true
		total += o.Size
		if size, ok := refs[o.Key]; ok {
			matched++
			if size > 0 && size != o.Size {
				wrong++
			}
		}
	}
	fmt.Printf("R2: objects=%d bytes=%d missing=%d size mismatches=%d unreferenced=%d\n", len(items), total, len(refs)-matched, wrong, len(items)-matched)
	if matched != len(refs) || wrong > 0 {
		return errors.New("inconsistent database and R2, check the source or retry during a quiet period")
	}
	return nil
}
