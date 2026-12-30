package main

import (
	"context"
	"flag"
	"log"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/config"
	"github.com/FhLk/SDMS-Backend/internal/database"
	"github.com/FhLk/SDMS-Backend/internal/migration"
)

func main() {
	loginLimitsOnly := flag.Bool("login-limits-only", false, "Add the private login rate limit table to an existing database")
	personalOnly := flag.Bool("personal-only", false, "Add private drafts and notifications to an existing database")
	fieldTypesOnly := flag.Bool("field-types-only", false, "Enable all supported topic field types in an existing database")
	flag.BoolVar(fieldTypesOnly, "link-fields-only", false, "Alias for -field-types-only")
	permissionsOnly := flag.Bool("permissions-only", false, "Grant required private API privileges without changing schema or data")
	runtimeRole := flag.String("runtime-role", "", "Existing private database role used by the running API")
	flag.Parse()
	log.SetFlags(log.Ldate | log.Ltime | log.LUTC)
	narrowModes := 0
	for _, enabled := range []bool{*personalOnly, *fieldTypesOnly, *permissionsOnly, *loginLimitsOnly} {
		if enabled {
			narrowModes++
		}
	}
	if narrowModes > 1 {
		log.Fatal("choose only one of -personal-only, -field-types-only, -login-limits-only or -permissions-only")
	}
	if *permissionsOnly && *runtimeRole == "" {
		log.Fatal("-permissions-only requires -runtime-role")
	}

	cfg, err := config.LoadForMigration()
	if err != nil {
		log.Fatalf("initialize database failed: load configuration: %v", err)
	}

	// OpenForMigration สร้าง schema sdms ให้เองเมื่อใช้ PostgreSQL local.
	openDatabase := database.OpenForMigration
	if *permissionsOnly {
		openDatabase = database.Open
	}
	db, err := openDatabase(context.Background(), cfg.Database)
	if err != nil {
		log.Fatalf("initialize database failed: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		log.Fatalf("initialize database failed: access database connection: %v", err)
	}
	defer func() {
		if err := sqlDB.Close(); err != nil {
			log.Printf("close database connection: %v", err)
		}
	}()

	// สร้างตารางและ seed ด้วยเวลาปัจจุบันเพื่อเลือกปีการศึกษาและภาคเรียน.
	migrate := func() error { return migration.Up(db, time.Now()) }
	if *loginLimitsOnly {
		migrate = func() error { return migration.LoginLimits(db) }
	}
	if *personalOnly {
		migrate = func() error { return migration.PersonalWorkspace(db) }
	}
	if *fieldTypesOnly {
		migrate = func() error { return migration.TopicFieldTypes(db) }
	}
	if *permissionsOnly {
		migrate = func() error { return nil }
	}
	if err := migrate(); err != nil {
		log.Fatalf("initialize database failed: %v", err)
	}
	if *runtimeRole != "" {
		if err := migration.RuntimePrivileges(db, *runtimeRole); err != nil {
			log.Fatalf("configure runtime privileges failed: %v", err)
		}
		log.Printf("runtime privileges configured for role %q", *runtimeRole)
	}

	log.Printf("database initialized successfully (schema %q)", cfg.Database.Schema)
}
