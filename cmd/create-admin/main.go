package main

import (
	"context"
	"flag"
	"log"
	"os"

	"github.com/FhLk/SDMS-Backend/internal/admin"
	"github.com/FhLk/SDMS-Backend/internal/config"
	"github.com/FhLk/SDMS-Backend/internal/database"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/tenant"
)

func main() {
	log.SetFlags(log.Ldate | log.Ltime | log.LUTC)

	// รองรับทั้ง flag และ environment variable โดยแนะนำให้ส่งรหัสผ่านผ่าน environment
	// เพื่อไม่ให้รหัสผ่านถูกบันทึกไว้ใน command history.
	username := flag.String("username", os.Getenv("INITIAL_ADMIN_USERNAME"), "admin username")
	password := flag.String("password", os.Getenv("INITIAL_ADMIN_PASSWORD"), "admin password")
	prefix := flag.String("prefix", os.Getenv("INITIAL_ADMIN_PREFIX"), "admin name prefix")
	firstName := flag.String("first-name", os.Getenv("INITIAL_ADMIN_FIRST_NAME"), "admin first name")
	lastName := flag.String("last-name", os.Getenv("INITIAL_ADMIN_LAST_NAME"), "admin last name")
	code := flag.String("school", "main", "school code")
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("create admin failed: load configuration: %v", err)
	}

	db, err := database.Open(context.Background(), cfg.Database)
	if err != nil {
		log.Fatalf("create admin failed: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		log.Fatalf("create admin failed: access database connection: %v", err)
	}
	defer func() {
		if err := sqlDB.Close(); err != nil {
			log.Printf("close database connection: %v", err)
		}
	}()

	var s model.School
	if err := db.Where("code=?", *code).Take(&s).Error; err != nil {
		log.Fatal(err)
	}
	created, err := admin.Create(tenant.WithSchool(context.Background(), s.ID), db, admin.CreateInput{
		Username:  *username,
		Password:  *password,
		Prefix:    *prefix,
		FirstName: *firstName,
		LastName:  *lastName,
	})
	if err != nil {
		log.Fatalf("create admin failed: %v", err)
	}

	log.Printf("admin %q created successfully (uuid=%s)", created.Username, created.ID)
}
