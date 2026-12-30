package upload

import (
	"context"
	"fmt"
	"net/url"
	"os"

	"github.com/FhLk/SDMS-Backend/internal/config"
)

// NewObjectStore สร้าง adapter ตามค่าเดียวใน .env เพื่อให้ service ใช้ flow เดิมทุก environment.
func NewObjectStore(ctx context.Context, cfg config.UploadConfig) (ObjectStore, error) {
	switch cfg.Driver {
	case "local":
		return NewLocalStore(cfg.LocalDirectory)
	case "r2":
		if os.Getenv("SDMS_LOCAL_TEST") == "1" {
			endpoint, err := url.Parse(cfg.R2.Endpoint)
			if err != nil || endpoint.Scheme != "http" || endpoint.Hostname() != "127.0.0.1" {
				return nil, fmt.Errorf("local tests require a loopback storage endpoint")
			}
		}
		return NewR2Store(ctx, cfg.R2)
	default:
		return nil, fmt.Errorf("unsupported file storage driver %q", cfg.Driver)
	}
}
