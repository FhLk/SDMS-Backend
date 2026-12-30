package upload

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"sync"

	"github.com/FhLk/SDMS-Backend/internal/config"
	"github.com/FhLk/SDMS-Backend/internal/tenant"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

var ErrSchoolStorage = errors.New("storage unavailable for this school")

type Resolver struct {
	db     *gorm.DB
	cfg    config.UploadConfig
	stores sync.Map
}

func NewResolver(db *gorm.DB, cfg config.UploadConfig) *Resolver { return &Resolver{db: db, cfg: cfg} }

func (r *Resolver) resolve(ctx context.Context) (ObjectStore, error) {
	id := tenant.ID(ctx)
	if id == uuid.Nil {
		return nil, tenant.ErrMissing
	}
	if store, ok := r.stores.Load(id); ok {
		return store.(ObjectStore), nil
	}
	school, ok := tenant.Record(ctx)
	if !ok {
		if err := r.db.WithContext(ctx).Where("id=?", id).Take(&school).Error; err != nil {
			return nil, ErrSchoolStorage
		}
	}
	cfg := r.cfg
	if school.Code == "" {
		return nil, ErrSchoolStorage
	}
	if school.Code != "main" {
		if cfg.Driver == "local" {
			cfg.LocalDirectory = filepath.Join(cfg.LocalDirectory+"-schools", id.String())
		} else {
			var ok bool
			cfg.R2, ok = cfg.SchoolR2[school.Code]
			if !ok {
				return nil, ErrSchoolStorage
			}
		}
	}
	store, err := NewObjectStore(ctx, cfg)
	if err != nil {
		return nil, ErrSchoolStorage
	}
	actual, _ := r.stores.LoadOrStore(id, store)
	return actual.(ObjectStore), nil
}

func (r *Resolver) CheckStorage(ctx context.Context) error { _, err := r.resolve(ctx); return err }
func (r *Resolver) RootID() string                         { return "" }
func (r *Resolver) EnsureFolder(ctx context.Context, parent, name string) (string, error) {
	s, err := r.resolve(ctx)
	if err != nil {
		return "", err
	}
	if parent == "" {
		parent = s.RootID()
	}
	return s.EnsureFolder(ctx, parent, name)
}

func (r *Resolver) Put(ctx context.Context, folder, name, mime string, size int64, body io.Reader) (string, error) {
	s, err := r.resolve(ctx)
	if err != nil {
		return "", err
	}
	if folder == "" {
		folder = s.RootID()
	}
	return s.Put(ctx, folder, name, mime, size, body)
}

func (r *Resolver) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	s, err := r.resolve(ctx)
	if err != nil {
		return nil, err
	}
	return s.Open(ctx, key)
}

func (r *Resolver) Trash(ctx context.Context, key string) error {
	s, err := r.resolve(ctx)
	if err != nil {
		return err
	}
	return s.Trash(ctx, key)
}
