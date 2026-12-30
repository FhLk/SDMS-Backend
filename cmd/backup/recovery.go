package main

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"filippo.io/age"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/jackc/pgx/v5"
)

func restoreDatabase(ctx context.Context, m snapshot, load func(*pgx.ConnConfig) error) error {
	cfg, err := databaseConfig(os.Getenv("RESTORE_DATABASE_URL"))
	if err != nil {
		return fmt.Errorf("RESTORE_DATABASE_URL: %w", err)
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return dbError("connect to restore target", err)
	}
	defer conn.Close(ctx)
	var occupied bool
	if err := conn.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM pg_namespace WHERE nspname=$1)", m.Schema).Scan(&occupied); err != nil {
		return dbError("check restore target", err)
	}
	if occupied {
		return errors.New("restore refused: schema already exists, use a fresh destination")
	}
	if err := load(cfg); err != nil {
		return err
	}
	var count int
	if err = conn.QueryRow(ctx, "SELECT count(*) FROM pg_tables WHERE schemaname=$1", m.Schema).Scan(&count); err != nil {
		return dbError("verify restored tables", err)
	}
	if count != m.Tables {
		return fmt.Errorf("restored %d tables, expected %d", count, m.Tables)
	}
	fmt.Printf("Restored %d tables in schema %s. Reapply runtime grants before cutover.\n", count, m.Schema)
	return nil
}

func restoreLegacyDatabase(ctx context.Context, filename string, key *age.HybridIdentity, m snapshot) error {
	return restoreDatabase(ctx, m, func(cfg *pgx.ConnConfig) error {
		return decrypted(ctx, filename, key, func(r io.Reader) error {
			tr := tar.NewReader(r)
			h, err := tr.Next()
			if err != nil || h.Name != "database.dump" || h.Size != m.DumpSize {
				return errors.New("invalid database entry")
			}
			if err := restoreDB(ctx, cfg, tr); err != nil {
				return err
			}
			_, err = io.Copy(io.Discard, r)
			return err
		})
	})
}

func destination(env, prefix string, m snapshot) (bucket, error) {
	b, err := openBucket(env, prefix)
	if err != nil {
		return bucket{}, err
	}
	if b.name == m.Bucket || b.name == setting("R2_BUCKET", "") {
		return bucket{}, errors.New("destination must be a separate bucket")
	}
	return b, nil
}

func (b bucket) putAndCheck(ctx context.Context, o object, body io.Reader) error {
	put := &s3.PutObjectInput{
		Bucket: &b.name, Key: &o.Key, Body: body, ContentLength: &o.Size, IfNoneMatch: aws.String("*"),
	}
	if o.ContentType != "" {
		put.ContentType = &o.ContentType
	}
	// R2 files are streamed directly from a verified archive, not seekable files.
	_, err := b.client.PutObject(ctx, put, func(options *s3.Options) {
		options.APIOptions = append(options.APIOptions, v4.SwapComputePayloadSHA256ForUnsignedPayloadMiddleware)
	})
	if err != nil {
		return r2Error("write to separate bucket without overwrite", err)
	}
	out, err := b.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &b.name, Key: &o.Key})
	if err != nil {
		return r2Error("read back destination object", err)
	}
	defer out.Body.Close()
	hash := sha256.New()
	n, err := io.Copy(hash, out.Body)
	if err != nil || n != o.Size || hex.EncodeToString(hash.Sum(nil)) != o.SHA256 {
		return errors.New("destination verification failed")
	}
	return nil
}

func emptyDestination(ctx context.Context, m snapshot) (bucket, error) {
	b, err := destination("RESTORE_", m.Prefix, m)
	if err != nil {
		return bucket{}, err
	}
	list, err := b.client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: &b.name, Prefix: &b.prefix, MaxKeys: aws.Int32(1)})
	if err != nil {
		return bucket{}, r2Error("check restore location", err)
	}
	if len(list.Contents) > 0 {
		return bucket{}, errors.New("restore refused: target prefix is not empty")
	}
	if b.name == setting("BACKUP_R2_BUCKET", "") {
		return bucket{}, errors.New("restore bucket must differ from backup bucket")
	}
	return b, nil
}

func restoreObjects(ctx context.Context, filename string, key *age.HybridIdentity, m snapshot) error {
	b, err := emptyDestination(ctx, m)
	if err != nil {
		return err
	}
	err = decrypted(ctx, filename, key, func(r io.Reader) error {
		tr := tar.NewReader(r)
		if _, err := tr.Next(); err != nil {
			return err
		}
		for i, o := range m.Objects {
			h, err := tr.Next()
			if err != nil || h.Name != "r2/"+o.Key || h.Size != o.Size {
				return fmt.Errorf("unexpected object %d", i+1)
			}
			if err = b.putAndCheck(ctx, o, tr); err != nil {
				return fmt.Errorf("object %d: %w", i+1, err)
			}
		}
		_, err := io.Copy(io.Discard, r)
		return err
	})
	if err == nil {
		fmt.Printf("Restored and verified %d objects\n", len(m.Objects))
	}
	return err
}

// upload only copies an already verified ciphertext. No source credentials
// are used for the destination and no remote files are removed.
func upload(ctx context.Context, filename string, m snapshot) error {
	b, err := destination("BACKUP_", setting("BACKUP_R2_PREFIX", "sdms-backups"), m)
	if err != nil {
		return err
	}
	name := filepath.Base(filename)
	if !archiveName(name) {
		return errors.New("expected .tar.age file")
	}
	f, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return err
	}
	if n > 5<<30 {
		return errors.New("single upload limited to 5 GiB; use a multipart client for this encrypted archive")
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	o := object{Key: b.prefix + name, Size: n, ContentType: "application/octet-stream", SHA256: hex.EncodeToString(h.Sum(nil))}
	if err := b.putAndCheck(ctx, o, f); err != nil {
		return err
	}
	fmt.Println("Uploaded and verified encrypted backup:", o.Key)
	return nil
}
