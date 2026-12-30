// Package testutil supplies isolated PostgreSQL schemas for integration tests.
package testutil

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/config"
	"github.com/FhLk/SDMS-Backend/internal/migration"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/tenant"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// PostgreSQL creates a fresh schema, migrates it, and drops only that schema on
// cleanup. All pooled connections use its search_path, including race tests.
func PostgreSQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("SDMS_INTEGRATION_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SDMS_INTEGRATION_DATABASE_URL to run PostgreSQL integration tests")
	}
	if dsn != config.LocalTestDSN {
		t.Fatal("integration tests require isolated local database")
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "admin_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	cfg.RuntimeParams["search_path"] = schema
	sqlDB := stdlib.OpenDB(*cfg)
	sqlDB.SetMaxOpenConns(8)
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{TranslateError: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE SCHEMA "` + schema + `"`).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Exec(`DROP SCHEMA "` + schema + `" CASCADE`).Error; err != nil {
			t.Errorf("clean test schema: %v", err)
		}
	})
	if err := db.AutoMigrate(&model.School{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.School{ID: MainID, Code: "main", Name: "Main"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := migration.Up(db, time.Now()); err != nil {
		t.Fatal(err)
	}
	// Populate ownership on legacy fixtures only. Application code has no default.
	if err := db.Callback().Create().Before("gorm:before_create").Register("fixtures:main", func(q *gorm.DB) {
		st := q.Statement
		if st.Schema == nil || tenant.ID(st.Context) != uuid.Nil {
			return
		}
		field := st.Schema.LookUpField("SchoolID")
		if field == nil {
			return
		}
		set := func(v reflect.Value) {
			if _, zero := field.ValueOf(st.Context, v); zero {
				q.AddError(field.Set(st.Context, v, MainID))
			}
		}
		v := st.ReflectValue
		switch v.Kind() {
		case reflect.Slice, reflect.Array:
			for i := 0; i < v.Len(); i++ {
				set(v.Index(i))
			}
		case reflect.Struct:
			set(v)
		}
	}); err != nil {
		t.Fatal(err)
	}
	return db
}

var MainID = uuid.MustParse("0199d16f-4f09-7c20-8cc7-e8c3363ea1b0")

func MainContext() context.Context { return tenant.WithSchool(context.Background(), MainID) }
