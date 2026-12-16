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

	"github.com/FhLk/SDMS-Backend/internal/auth"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/google/uuid"
)

type avatarAccountStub struct {
	profile auth.Profile
}

func (a *avatarAccountStub) AvatarKey(_ context.Context, _ auth.Profile, _ uuid.UUID) (string, error) {
	return a.profile.User.AvatarKey, nil
}

func (a *avatarAccountStub) SwapAvatar(_ context.Context, token, key string) (auth.Profile, string, error) {
	if token != "valid" {
		return auth.Profile{}, "", auth.ErrUnauthenticated
	}
	old := a.profile.User.AvatarKey
	a.profile.User.AvatarKey = key
	return a.profile, old, nil
}

func TestAvatarWithR2(t *testing.T) {
	client := &fakeR2Client{}
	store := &R2Store{client: client, bucket: "sdms-files", prefix: "sdms"}
	service := NewAvatarService(store, &avatarAccountStub{})
	ctx := t.Context()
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
		if removed := aws.ToString(client.deleted.Key); removed == key || removed != aws.ToString(client.put.Key) {
			t.Fatal("failed update did not clean up only the rejected file")
		}
		if _, err := service.Delete(ctx, "valid"); err != nil || aws.ToString(client.deleted.Key) != key {
			t.Fatalf("delete avatar: %v", err)
		}
	}
}
