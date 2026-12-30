package main

import (
	"context"
	"flag"
	"log"
	"os"

	"github.com/FhLk/SDMS-Backend/internal/config"
	"github.com/FhLk/SDMS-Backend/internal/database"
	"github.com/FhLk/SDMS-Backend/internal/school"
)

func main() {
	var input school.Input
	flag.StringVar(&input.Code, "code", "", "unique school code")
	flag.StringVar(&input.Name, "name", "", "school name")
	flag.IntVar(&input.Year, "year", 0, "academic year (BE)")
	flag.IntVar(&input.Semester, "semester", 0, "semester (1 or 2)")
	flag.StringVar(&input.Admin.Username, "admin-username", "", "first admin username")
	flag.StringVar(&input.Admin.FirstName, "admin-first-name", "", "admin first name")
	flag.StringVar(&input.Admin.LastName, "admin-last-name", "", "admin last name")
	flag.StringVar(&input.Admin.Prefix, "admin-prefix", "", "admin title")
	flag.Parse()
	input.Admin.Password = os.Getenv("INITIAL_ADMIN_PASSWORD")
	if input.Admin.Password == "" {
		log.Fatal("set INITIAL_ADMIN_PASSWORD")
	}
	cfg, err := config.LoadForMigration()
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	db, err := database.Open(ctx, cfg.Database)
	if err != nil {
		log.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()
	created, err := school.Create(ctx, db, input)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("created school %s (%s)", created.Code, created.ID)
}
