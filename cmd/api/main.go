package main

import (
	"context"
	"errors"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/admin"
	"github.com/FhLk/SDMS-Backend/internal/auth"
	"github.com/FhLk/SDMS-Backend/internal/config"
	"github.com/FhLk/SDMS-Backend/internal/database"
	"github.com/FhLk/SDMS-Backend/internal/division"
	"github.com/FhLk/SDMS-Backend/internal/executive"
	"github.com/FhLk/SDMS-Backend/internal/home"
	"github.com/FhLk/SDMS-Backend/internal/notification"
	"github.com/FhLk/SDMS-Backend/internal/portfolio"
	"github.com/FhLk/SDMS-Backend/internal/search"
	"github.com/FhLk/SDMS-Backend/internal/server"
	"github.com/FhLk/SDMS-Backend/internal/submission"
	"github.com/FhLk/SDMS-Backend/internal/topic"
	"github.com/FhLk/SDMS-Backend/internal/upload"
	"github.com/gofiber/fiber/v3"
)

func main() {
	// Keep timestamps consistent across machines and deployment environments.
	log.SetFlags(log.Ldate | log.Ltime | log.LUTC)

	// Load and validate every required setting before starting any dependency.
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("application startup failed: load configuration: %v", err)
	}

	// context นี้ยกเลิกทั้ง cleanup และคำขอเริ่มต้นของ external storage ตอนปิด process.
	runtimeContext, cancelRuntime := context.WithCancel(context.Background())
	defer cancelRuntime()

	// database.Open also pings PostgreSQL. The API must not start when the
	// database is unavailable because every later feature depends on it.
	db, err := database.Open(runtimeContext, cfg.Database)
	if err != nil {
		log.Fatalf("application startup failed: %v", err)
	}

	// GORM wraps database/sql. Keep the underlying pool so it can be closed
	// cleanly when the process exits.
	sqlDB, err := db.DB()
	if err != nil {
		log.Fatalf("application startup failed: access database connection: %v", err)
	}
	defer func() {
		if err := sqlDB.Close(); err != nil {
			log.Printf("close database connection: %v", err)
		}
	}()

	// The authentication service shares the application database connection and
	// owns persistent sessions whose lifetime comes from runtime configuration.
	authService, err := auth.New(db, cfg.Auth.SessionTTL, cfg.JWTSecret)
	if err != nil {
		log.Fatalf("application startup failed: configure authentication: %v", err)
	}
	userAdminService := admin.NewUserService(db)
	organizationAdminService := admin.NewOrganizationService(db)
	topicService := topic.NewService(db)
	objectStore, err := upload.NewObjectStore(runtimeContext, cfg.Uploads)
	if err != nil {
		log.Fatalf("application startup failed: create upload storage: %v", err)
	}
	uploadService := upload.NewService(db, objectStore, cfg.Uploads.StagedTTL)
	submissionService := submission.NewService(db, objectStore)
	homeService := home.NewService(db)
	portfolioService := portfolio.NewService(db, objectStore)
	searchService := search.NewService(db)
	app := server.New(server.Dependencies{
		Auth:               authService,
		AccountSelf:        authService,
		Avatars:            upload.NewAvatarService(objectStore, authService),
		Drafts:             submissionService,
		Notifications:      notification.NewService(db),
		AuthConfig:         cfg.Auth,
		UserAdmin:          userAdminService,
		OrganizationAdmin:  organizationAdminService,
		AdminInsights:      admin.NewInsightsService(db),
		ExecutiveReports:   executive.NewService(db),
		DivisionReports:    executive.NewService(db),
		DivisionMonitoring: division.NewService(db),
		Topics:             topicService,
		Uploads:            uploadService,
		Submissions:        submissionService,
		Home:               homeService,
		Portfolio:          portfolioService,
		Search:             searchService,
	})
	// เริ่มกวาดทันทีหนึ่งครั้ง แล้วทำซ้ำตาม interval โดย error รอบหนึ่งไม่หยุด HTTP server.
	go runUploadCleanup(runtimeContext, uploadService, cfg.Uploads.CleanupInterval)
	go runLoginLimitCleanup(runtimeContext, authService)
	// Listen runs in a goroutine so the main goroutine can wait for either a
	// server failure or an operating-system shutdown signal.
	serverErrors := make(chan error, 1)
	go func() {
		log.Printf("HTTP server listening on %s", cfg.Server.Address())
		serverErrors <- app.Listen(cfg.Server.Address(), fiber.ListenConfig{
			DisableStartupMessage: false,
		})
	}()

	// SIGINT handles Ctrl+C, while SIGTERM is used by Docker and most process
	// managers when replacing or stopping an application instance.
	shutdownSignals := make(chan os.Signal, 1)
	signal.Notify(shutdownSignals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(shutdownSignals)

	select {
	case err := <-serverErrors:
		// A listener error is fatal because the API can no longer serve requests.
		if err != nil && !errors.Is(err, fiber.ErrServiceUnavailable) {
			log.Fatalf("HTTP server stopped unexpectedly: %v", err)
		}
	case sig := <-shutdownSignals:
		log.Printf("received %s; shutting down", sig)
		// Give in-flight requests time to finish, but do not let shutdown wait
		// forever for a stuck connection.
		if err := app.ShutdownWithTimeout(10 * time.Second); err != nil {
			log.Printf("HTTP server shutdown failed: %v", err)
		}
	}
}

func runLoginLimitCleanup(ctx context.Context, service *auth.Service) {
	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()
	for {
		if err := service.CleanupLoginLimits(ctx); err != nil && ctx.Err() == nil {
			log.Printf("cleanup expired login limits: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type expiredUploadCleaner interface {
	CleanupExpired(context.Context) (int, error)
	CleanupDeletions(context.Context) (int, error)
}

func runUploadCleanup(ctx context.Context, cleaner expiredUploadCleaner, interval time.Duration) {
	retry := func() {
		cleaned, err := cleaner.CleanupDeletions(ctx)
		if err != nil && ctx.Err() == nil {
			log.Printf("storage deletion retry: %v", err)
		}
		if cleaned > 0 {
			log.Printf("completed %d pending storage deletions", cleaned)
		}
	}
	run := func() {
		cleaned, err := cleaner.CleanupExpired(ctx)
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				log.Printf("cleanup expired uploads failed: %v", err)
			}
			return
		}
		if cleaned > 0 {
			log.Printf("queued %d expired staged uploads for deletion", cleaned)
		}
	}

	run()
	retry()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	retries := time.NewTicker(time.Minute)
	defer retries.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-retries.C:
			retry()
		case <-ticker.C:
			run()
		}
	}
}
