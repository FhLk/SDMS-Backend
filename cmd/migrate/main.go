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
	personalOnly := flag.Bool("personal-only", false, "Add private drafts and notifications to an existing database")
	linkFieldsOnly := flag.Bool("link-fields-only", false, "Enable external link fields in an existing database")
	flag.Parse()
	log.SetFlags(log.Ldate | log.Ltime | log.LUTC)
	if *personalOnly && *linkFieldsOnly {
		log.Fatal("choose only one of -personal-only or -link-fields-only")
	}

	cfg, err := config.LoadForMigration()
	if err != nil {
		log.Fatalf("initialize database failed: load configuration: %v", err)
	}

	// OpenForMigration สร้าง schema sdms ให้เองเมื่อใช้ PostgreSQL local.
	db, err := database.OpenForMigration(context.Background(), cfg.Database)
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
	if *personalOnly {
		migrate = func() error { return migration.PersonalWorkspace(db) }
	}
	if *linkFieldsOnly {
		migrate = func() error { return migration.LinkFields(db) }
	}
	if err := migrate(); err != nil {
		log.Fatalf("initialize database failed: %v", err)
	}

	log.Printf("database initialized successfully (schema %q)", cfg.Database.Schema)
}
