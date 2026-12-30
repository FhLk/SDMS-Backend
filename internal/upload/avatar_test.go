package upload

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image/png"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/auth"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/storagecleanup"
	"github.com/FhLk/SDMS-Backend/internal/testutil"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

type avatarAccountStub struct {
	profile auth.Profile
}

func TestR2AvatarDeletionRetryWithPostgreSQL(t *testing.T) {
	db := testutil.PostgreSQL(t)
	hash, err := bcrypt.GenerateFromPassword([]byte("password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	account := model.User{Username: "teacher", FirstName: "Teacher", PasswordHash: string(hash), AvatarKey: "sdms/avatars/previous.png"}
	if err := db.Create(&account).Error; err != nil {
		t.Fatal(err)
	}
	accounts, err := auth.New(db, time.Hour, strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	session, err := accounts.Login(testutil.MainContext(), auth.LoginInput{Username: account.Username, Password: "password"})
	if err != nil {
		t.Fatal(err)
	}
	client := &fakeR2Client{deleteErr: errors.New("R2 offline")}
	store := &R2Store{client: client, bucket: "sdms-files", prefix: "sdms"}
	avatars := NewAvatarService(store, accounts)
	if _, err := avatars.Delete(testutil.MainContext(), session.Token); err != nil {
		t.Fatal(err)
	}
	profile, err := accounts.CurrentUser(testutil.MainContext(), session.Token)
	if err != nil || profile.User.AvatarKey != "" {
		t.Fatalf("old avatar still visible: %v", err)
	}
	var job model.StorageDeletion
	if err := db.Take(&job).Error; err != nil || job.ObjectKey != account.AvatarKey || job.Attempts != 1 {
		t.Fatalf("pending R2 deletion: %+v, %v", job, err)
	}
	client.deleteErr, client.deleted = nil, nil
	if err := db.Model(&job).Update("next_retry_at", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	worker := NewService(db, store, time.Hour)
	if n, err := worker.CleanupDeletions(testutil.MainContext()); err != nil || n != 1 || client.deleted == nil || aws.ToString(client.deleted.Key) != account.AvatarKey {
		t.Fatalf("R2 retry: %d, %v", n, err)
	}
}

func (a *avatarAccountStub) AvatarKey(_ context.Context, _ auth.Profile, _ uuid.UUID) (string, error) {
	return a.profile.User.AvatarKey, nil
}

func (a *avatarAccountStub) SwapAvatar(_ context.Context, token, key string, _ storagecleanup.Remover) (auth.Profile, error) {
	if token != "valid" {
		return auth.Profile{}, auth.ErrUnauthenticated
	}
	a.profile.User.AvatarKey = key
	return a.profile, nil
}

func TestAvatarWithR2(t *testing.T) {
	client := &fakeR2Client{}
	store := &R2Store{client: client, bucket: "sdms-files", prefix: "sdms"}
	service := NewAvatarService(store, &avatarAccountStub{})
	ctx := testutil.MainContext()
	// One-pixel PNG and WebP with trailing bytes that must not reach storage.
	for _, pixel := range []string{
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=",
		"UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA",
	} {
		data, err := base64.StdEncoding.DecodeString(pixel)
		if err != nil {
			t.Fatal(err)
		}
		profile, err := service.Upload(ctx, "valid", bytes.NewReader(append(data, "private-data"...)))
		if err != nil {
			t.Fatal(err)
		}
		key := profile.User.AvatarKey
		if !strings.HasPrefix(key, "sdms/avatars/") || aws.ToString(client.put.Key) != key || aws.ToString(client.put.ContentType) != "image/png" {
			t.Fatalf("unexpected object: %v", client.put)
		}
		body, err := io.ReadAll(client.put.Body)
		if err != nil || bytes.Contains(body, []byte("private-data")) {
			t.Fatalf("invalid stored content: %v", err)
		}
		if _, err := png.Decode(bytes.NewReader(body)); err != nil {
			t.Fatal(err)
		}
		stream, err := service.Open(ctx, profile, profile.User.ID)
		if err != nil {
			t.Fatal(err)
		}
		stream.Close()
		if aws.ToString(client.got.Key) != key {
			t.Fatal("opened an unrelated object")
		}
		if _, err := service.Upload(ctx, "expired", bytes.NewReader(data)); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Fatalf("expired session: %v", err)
		}
		if client.deleted != nil {
			t.Fatal("avatar handler bypassed transactional cleanup")
		}
		if profile, err := service.Delete(ctx, "valid"); err != nil || profile.User.AvatarKey != "" {
			t.Fatalf("delete avatar: %v", err)
		}
	}
}
