// audit-fixtures prepares and removes explicitly named API audit data.
// It never replaces a head or changes an academic period in a remote database.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/admin"
	"github.com/FhLk/SDMS-Backend/internal/config"
	"github.com/FhLk/SDMS-Backend/internal/database"
	"github.com/FhLk/SDMS-Backend/internal/migration"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/storagecleanup"
	"github.com/FhLk/SDMS-Backend/internal/tenant"
	"github.com/FhLk/SDMS-Backend/internal/topic"
	"github.com/FhLk/SDMS-Backend/internal/upload"
	"github.com/google/uuid"
	"github.com/xuri/excelize/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type credential struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Role     string `json:"role"`
	ID       string `json:"user_id"`
}

func main() {
	credentialsPath := flag.String("credentials", "tmp/supabase-run/test-account-credentials.json", "Existing test account credentials (never printed)")
	manifestPath := flag.String("manifest", "", "Audit fixture manifest output")
	run := flag.String("run", "", "Unique lowercase hex audit run ID, 8 characters")
	isolated := flag.Bool("isolated", false, "Initialize only the local disposable audit database")
	testDivision := flag.Bool("test-division", false, "Add a temporary audit division and head without replacing existing heads")
	cleanup := flag.Bool("cleanup", false, "Remove only this run's audit fixtures")
	statePath := flag.String("state", "", "Audit state file listing created, unused academic years")
	flag.Parse()
	if len(*run) != 8 || strings.Trim(*run, "0123456789abcdef") != "" || *manifestPath == "" {
		log.Fatal("require an 8-character hex -run and -manifest")
	}
	if *isolated && *testDivision {
		log.Fatal("choose isolated mode or a temporary remote audit division")
	}
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	connectionURL, err := url.Parse(cfg.Database.DSN)
	if err != nil {
		log.Fatal(err)
	}
	if *isolated && (connectionURL.Hostname() != "127.0.0.1" || connectionURL.Port() != "55435" || connectionURL.Path != "/sdms_audit") {
		log.Fatal("isolated mode requires the disposable 127.0.0.1:55435/sdms_audit database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	db, err := database.OpenForMigration(ctx, cfg.Database)
	if err != nil {
		log.Fatal(err)
	}
	db = db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})
	sqlDB, err := db.DB()
	if err != nil {
		log.Fatal(err)
	}
	defer sqlDB.Close()
	if *isolated && !*cleanup {
		if err := migration.Up(db, time.Now()); err != nil {
			log.Fatal(err)
		}
	}
	var mainSchool model.School
	if err := db.Where("code=?", "main").Take(&mainSchool).Error; err != nil {
		log.Fatal(err)
	}
	ctx = tenant.WithSchool(ctx, mainSchool.ID)
	db = db.WithContext(ctx)
	if *cleanup {
		if err := removeFixtures(ctx, db, cfg, *run); err != nil {
			log.Fatal(err)
		}
		if *statePath != "" {
			stateBytes, err := os.ReadFile(*statePath)
			if err != nil {
				log.Fatal(err)
			}
			var state struct {
				Run          string `json:"run"`
				CreatedYears []struct {
					ID   uuid.UUID `json:"academic_year_id"`
					Year int16     `json:"year"`
				} `json:"createdYears"`
			}
			if err := json.Unmarshal(stateBytes, &state); err != nil {
				log.Fatal(err)
			}
			if state.Run != *run {
				log.Fatal("audit state belongs to another run")
			}
			for _, year := range state.CreatedYears {
				if year.Year < 2900 || year.Year > 2998 || year.ID == uuid.Nil {
					log.Fatal("unsafe fixture academic year")
				}
				if err := tenant.Direct(db).Where("uuid=? AND year=? AND is_current=false AND NOT EXISTS (SELECT 1 FROM topics WHERE academic_year_uuid=academic_years.uuid)", year.ID, year.Year).Delete(&model.AcademicYear{}).Error; err != nil {
					log.Fatal(err)
				}
			}
		}
		fmt.Println("Audit fixtures removed; original accounts, heads and academic period preserved")
		return
	}
	content, err := os.ReadFile(*credentialsPath)
	if err != nil {
		log.Fatal(err)
	}
	var credentials []credential
	if err := json.Unmarshal(content, &credentials); err != nil {
		log.Fatal(err)
	}
	if len(credentials) < 3 {
		log.Fatal("require administrator, executive and teacher credentials")
	}
	var auditDivision *model.Division
	if *testDivision {
		headCredential := credential{Username: "audit." + *run + ".head", Password: credentials[2].Password, Role: "division_head"}
		head, err := admin.NewUserService(db).CreateUser(ctx, admin.CreateUserInput{Username: headCredential.Username, Password: headCredential.Password, FirstName: "API Audit Head", LastName: *run})
		if err != nil {
			log.Fatal(err)
		}
		headCredential.ID = head.ID.String()
		credentials = append(credentials, headCredential)
		division := model.Division{SchoolID: tenant.ID(ctx), Code: "a" + (*run)[:7], Name: "API AUDIT " + *run + " division", ShortName: "API Audit", SortOrder: 100}
		if err := db.Create(&division).Error; err != nil {
			log.Fatal(err)
		}
		if _, err := admin.NewOrganizationService(db).SetDivisionHead(ctx, division.Code, head.ID); err != nil {
			log.Fatal(err)
		}
		auditDivision = &division
		if err := os.MkdirAll(filepath.Dir(*manifestPath), 0700); err != nil {
			log.Fatal(err)
		}
		encoded, _ := json.MarshalIndent(credentials, "", "  ")
		if err := os.WriteFile(filepath.Join(filepath.Dir(*manifestPath), "production-all-credentials.json"), encoded, 0600); err != nil {
			log.Fatal(err)
		}
		headEncoded, _ := json.MarshalIndent([]credential{headCredential}, "", "  ")
		if err := os.WriteFile(filepath.Join(filepath.Dir(*manifestPath), "production-head-credentials.json"), headEncoded, 0600); err != nil {
			log.Fatal(err)
		}
	}
	if *isolated {
		credentials = append(credentials, credential{Username: "test.head", Password: credentials[2].Password, Role: "division_head"})
		for i := range credentials {
			var user model.User
			query := tenant.Direct(db).Where("username=?", credentials[i].Username).Limit(1).Find(&user)
			if query.Error != nil {
				log.Fatal(query.Error)
			}
			if query.RowsAffected == 0 {
				user, err = admin.NewUserService(db).CreateUser(ctx, admin.CreateUserInput{Username: credentials[i].Username, Password: credentials[i].Password, FirstName: "Audit " + credentials[i].Role, IsAdmin: credentials[i].Role == "admin", IsExec: credentials[i].Role == "executive"})
				if err != nil {
					log.Fatal(err)
				}
			}
			credentials[i].ID = user.ID.String()
			if credentials[i].Role == "division_head" {
				if _, err := admin.NewOrganizationService(db).SetDivisionHead(ctx, "aca", user.ID); err != nil {
					log.Fatal(err)
				}
			}
		}
		encoded, _ := json.MarshalIndent(credentials, "", "  ")
		if err := os.MkdirAll(filepath.Dir(*manifestPath), 0700); err != nil {
			log.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(filepath.Dir(*manifestPath), "local-credentials.json"), encoded, 0600); err != nil {
			log.Fatal(err)
		}
	}
	var adminID uuid.UUID
	assignees := []uuid.UUID{}
	profiles := map[string]model.User{}
	for _, c := range credentials {
		var user model.User
		if err := tenant.Direct(db).Where("username=? AND deactivated_at IS NULL", c.Username).Take(&user).Error; err != nil {
			log.Fatal(err)
		}
		if user.IsAdmin != (c.Role == "admin") || user.IsExec != (c.Role == "executive") {
			log.Fatal("test account role mismatch")
		}
		profiles[c.Role] = user
		if user.IsAdmin {
			adminID = user.ID
		} else {
			assignees = append(assignees, user.ID)
		}
	}
	if adminID == uuid.Nil {
		log.Fatal("missing audit administrator")
	}
	var divisions []model.Division
	if err := tenant.Direct(db).Order("sort_order").Find(&divisions).Error; err != nil {
		log.Fatal(err)
	}
	var current model.AcademicYear
	if err := tenant.Direct(db).Where("is_current=true").Take(&current).Error; err != nil {
		log.Fatal(err)
	}
	fields := []topic.FieldInput{
		{Position: 1, Type: model.FieldText, Label: "Text", Required: true},
		{Position: 2, Type: model.FieldPara, Label: "Paragraph"},
		{Position: 3, Type: model.FieldNum, Label: "Number"},
		{Position: 4, Type: model.FieldDate, Label: "Date"},
		{Position: 5, Type: model.FieldChoice, Label: "Choice", Options: []string{"A", "B"}},
		{Position: 6, Type: model.FieldFile, Label: "File"},
		{Position: 7, Type: model.FieldLink, Label: "Link", Required: true},
		{Position: 8, Type: model.FieldMultiChoice, Label: "Multiple choices", Options: []string{"A", "B", "C"}, Required: true},
	}
	works := map[string]model.Topic{}
	workDivisionID := divisions[0].ID
	if auditDivision != nil {
		workDivisionID = auditDivision.ID
	}
	for _, kind := range []string{"public", "secret", "empty"} {
		work, err := topic.NewService(db).Create(ctx, topic.CreateInput{DivisionID: workDivisionID, CreatedByID: adminID, Title: "API AUDIT " + *run + " " + kind, DueDate: time.Now().AddDate(0, 0, 2).Format("2006-01-02"), IsSecret: kind == "secret", Fields: fields, AssigneeIDs: &assignees})
		if err != nil {
			log.Fatal(err)
		}
		works[kind] = work
	}
	manifest := map[string]any{"run": *run, "isolated": *isolated, "profiles": profiles, "divisions": divisions, "current_year": current, "topics": works}
	if auditDivision != nil {
		manifest["audit_division"] = auditDivision
	}
	encoded, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(*manifestPath), 0700); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(*manifestPath, encoded, 0600); err != nil {
		log.Fatal(err)
	}
	book := excelize.NewFile()
	defer book.Close()
	headers := []any{"คำนำหน้า", "ชื่อ", "นามสกุล", "username", "รหัสผ่านเริ่มต้น"}
	row := []any{"นาย", "API Audit", "Spreadsheet", "audit." + *run + ".xlsx", credentials[2].Password}
	if err := book.SetSheetRow("Sheet1", "A1", &headers); err != nil {
		log.Fatal(err)
	}
	if err := book.SetSheetRow("Sheet1", "A2", &row); err != nil {
		log.Fatal(err)
	}
	if err := book.SaveAs(filepath.Join(filepath.Dir(*manifestPath), "audit-import.xlsx")); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Prepared %d test topics and %d test roles; run=%s\n", len(works), len(profiles), *run)
}

func removeFixtures(ctx context.Context, db *gorm.DB, cfg config.Config, run string) error {
	var works []model.Topic
	if err := tenant.Direct(db.WithContext(ctx)).Where("title LIKE ?", "API AUDIT "+run+" %").Find(&works).Error; err != nil {
		return err
	}
	ids := []uuid.UUID{}
	for _, work := range works {
		ids = append(ids, work.ID)
	}
	if len(ids) > 0 {
		var files []model.File
		if err := tenant.TopicChild(db).Where("topic_uuid IN ?", ids).Find(&files).Error; err != nil {
			return err
		}
		store := upload.NewResolver(db, cfg.Uploads)
		if err := storagecleanup.Transaction(ctx, db, store, "", func(tx *gorm.DB, enqueue storagecleanup.Enqueue) error {
			for _, file := range files {
				if err := enqueue(file.ObjectKey); err != nil {
					return err
				}
			}
			for _, table := range []any{&model.SubmissionDraft{}, &model.Notification{}, &model.File{}, &model.Submission{}, &model.TopicAssignee{}, &model.TopicField{}, &model.Topic{}} {
				column := "topic_uuid"
				if _, ok := table.(*model.Topic); ok {
					column = "uuid"
				}
				scope := tenant.TopicChild
				if column == "uuid" {
					scope = tenant.Direct
				}
				if err := scope(tx).Where(column+" IN ?", ids).Delete(table).Error; err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	var users []model.User
	if err := tenant.Direct(db).Where("code=? AND name=? AND NOT EXISTS (SELECT 1 FROM topics WHERE topics.division_uuid=divisions.uuid)", "a"+run[:7], "API AUDIT "+run+" division").Delete(&model.Division{}).Error; err != nil {
		return err
	}
	if err := tenant.Direct(db).Where("username LIKE ?", "audit."+run+".%").Find(&users).Error; err != nil {
		return err
	}
	for _, user := range users {
		if err := tenant.Session(db).Delete(&model.Session{}, "user_uuid=?", user.ID).Error; err != nil {
			return err
		}
		if err := tenant.Direct(db).Delete(&model.User{}, "uuid=?", user.ID).Error; err != nil {
			return err
		}
	}
	return nil
}
