package upload

import (
	"bytes"
	"context"
	"errors"
	"image"
	_ "image/jpeg"
	"image/png"
	"io"
	"log"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/auth"
	"github.com/google/uuid"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	MaxAvatarSize      = 5 << 20
	maxAvatarDimension = 4096
	avatarDimension    = 512
)

var (
	ErrInvalidAvatar  = errors.New("avatar must be a valid JPEG, PNG or WebP up to 4096 pixels per side")
	ErrAvatarTooLarge = errors.New("avatar must not exceed 5 MiB")
)

type avatarAccounts interface {
	AvatarKey(context.Context, auth.Profile, uuid.UUID) (string, error)
	SwapAvatar(context.Context, string, string) (auth.Profile, string, error)
}

type AvatarService struct {
	store    ObjectStore
	accounts avatarAccounts
}

func NewAvatarService(store ObjectStore, accounts avatarAccounts) *AvatarService {
	return &AvatarService{store: store, accounts: accounts}
}

// Inspect dimensions before allocating pixels. Re-encoding strips metadata
// and trailing data, and gives every stored object the same media type.
func avatarPNG(file io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(file, MaxAvatarSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxAvatarSize {
		return nil, ErrAvatarTooLarge
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png" && format != "webp") ||
		cfg.Width < 1 || cfg.Height < 1 || max(cfg.Width, cfg.Height) > maxAvatarDimension {
		return nil, ErrInvalidAvatar
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ErrInvalidAvatar
	}
	if side := max(cfg.Width, cfg.Height); side > avatarDimension {
		w := max(1, cfg.Width*avatarDimension/side)
		h := max(1, cfg.Height*avatarDimension/side)
		dst := image.NewNRGBA(image.Rect(0, 0, w, h))
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, img.Bounds(), draw.Src, nil)
		img = dst
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *AvatarService) Upload(ctx context.Context, token string, file io.Reader) (auth.Profile, error) {
	data, err := avatarPNG(file)
	if err != nil {
		return auth.Profile{}, err
	}
	folder, err := s.store.EnsureFolder(ctx, s.store.RootID(), "avatars")
	if err != nil {
		return auth.Profile{}, err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return auth.Profile{}, err
	}
	key, err := s.store.Put(ctx, folder, id.String()+".png", "image/png", int64(len(data)), bytes.NewReader(data))
	if err != nil {
		return auth.Profile{}, err
	}
	return s.replace(ctx, token, key)
}

func (s *AvatarService) Delete(ctx context.Context, token string) (auth.Profile, error) {
	return s.replace(ctx, token, "")
}

func (s *AvatarService) replace(ctx context.Context, token, key string) (auth.Profile, error) {
	profile, obsolete, err := s.accounts.SwapAvatar(ctx, token, key)
	if err != nil {
		// A failed transaction leaves the original avatar in use.
		obsolete = key
	}
	if obsolete != "" {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if cleanupErr := s.store.Trash(cleanup, obsolete); cleanupErr != nil {
			log.Printf("remove unused avatar: %v", cleanupErr)
		}
	}
	return profile, err
}

func (s *AvatarService) Open(ctx context.Context, profile auth.Profile, userID uuid.UUID) (io.ReadCloser, error) {
	key, err := s.accounts.AvatarKey(ctx, profile, userID)
	if err != nil {
		return nil, err
	}
	if key == "" {
		return nil, ErrFileNotFound
	}
	return s.store.Open(ctx, key)
}
