package admin_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/admin"
	"github.com/FhLk/SDMS-Backend/internal/audit"
	"github.com/FhLk/SDMS-Backend/internal/migration"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/testutil"
	"github.com/FhLk/SDMS-Backend/internal/topic"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func createUser(t *testing.T, db *gorm.DB, name string, isAdmin bool) model.User {
	t.Helper()
	user, err := admin.NewUserService(db).CreateUser(context.Background(), admin.CreateUserInput{
		Username: name, FirstName: name, Password: "test-password", IsAdmin: isAdmin,
	})
	if err != nil {
		t.Fatal(err)
	}
	return user
}

func TestLastActiveAdminAndAuditRollback(t *testing.T) {
	db := testutil.PostgreSQL(t)
	user := createUser(t, db, "only-admin", true)
	service := admin.NewUserService(db)
	ctx := audit.WithActor(context.Background(), user.UUID, "Administrator")
	no := false
	for _, input := range []admin.UpdateUserInput{{IsAdmin: &no}, {IsActive: &no}, {IsAdmin: &no, IsActive: &no}} {
		if _, err := service.UpdateUser(ctx, user.UUID, input); !errors.Is(err, admin.ErrLastActiveAdmin) {
			t.Fatalf("remove last admin: %v", err)
		}
	}
	var count int64
	db.Model(&model.AuditLog{}).Where("action = 'user.updated'").Count(&count)
	if count != 0 {
		t.Fatal("rejected updates must not create success audit entries")
	}
	dormant := createUser(t, db, "inactive-admin", true)
	if _, err := service.UpdateUser(context.Background(), dormant.UUID, admin.UpdateUserInput{IsActive: &no}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.UpdateUser(ctx, user.UUID, admin.UpdateUserInput{IsAdmin: &no}); !errors.Is(err, admin.ErrLastActiveAdmin) {
		t.Fatalf("inactive admin must not count as remaining: %v", err)
	}

	// Simulate an unavailable audit sink. The user update must roll back too.
	if err := db.Exec("ALTER TABLE audit_logs ADD CONSTRAINT reject_updates CHECK (action <> 'user.updated') NOT VALID").Error; err != nil {
		t.Fatal(err)
	}
	name := "Changed"
	if _, err := service.UpdateUser(ctx, user.UUID, admin.UpdateUserInput{FirstName: &name}); err == nil {
		t.Fatal("expected audit failure")
	}
	var unchanged model.User
	if err := db.First(&unchanged, "uuid = ?", user.UUID).Error; err != nil {
		t.Fatal(err)
	}
	if unchanged.FirstName != user.FirstName {
		t.Fatal("user changed despite audit failure")
	}
	if err := db.Exec("ALTER TABLE audit_logs DROP CONSTRAINT reject_updates").Error; err != nil {
		t.Fatal(err)
	}

	createUser(t, db, "second-admin", true)
	if _, err := service.UpdateUser(ctx, user.UUID, admin.UpdateUserInput{IsAdmin: &no}); err != nil {
		t.Fatalf("remove admin when another is active: %v", err)
	}
	page, err := admin.NewInsightsService(db).ListAuditLogs(ctx, admin.AuditFilter{Action: "user.updated", ActorUUID: &user.UUID})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("audit filter: %+v, %v", page, err)
	}
	if page.Items[0].ActorName != "Administrator" || page.Items[0].TargetUUID == nil || *page.Items[0].TargetUUID != user.UUID {
		t.Fatal("audit actor/target missing")
	}
	if !strings.Contains(string(page.Items[0].Metadata), `"is_admin": false`) {
		t.Fatalf("role change not recorded: %s", page.Items[0].Metadata)
	}
}

func TestConcurrentAdminRemovalKeepsOneActiveAdmin(t *testing.T) {
	for _, deactivate := range []bool{false, true} {
		name := "demote"
		if deactivate {
			name = "deactivate"
		}
		t.Run(name, func(t *testing.T) { testConcurrentAdminRemoval(t, deactivate) })
	}
}

func testConcurrentAdminRemoval(t *testing.T, deactivate bool) {
	db := testutil.PostgreSQL(t)
	first := createUser(t, db, "admin-one", true)
	second := createUser(t, db, "admin-two", true)
	service := admin.NewUserService(db)
	start := make(chan struct{})
	results := make(chan error, 2)
	no := false
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, id := range []uuid.UUID{first.UUID, second.UUID} {
		go func(id uuid.UUID) {
			<-start
			input := admin.UpdateUserInput{IsAdmin: &no}
			if deactivate {
				input = admin.UpdateUserInput{IsActive: &no}
			}
			_, err := service.UpdateUser(audit.WithActor(ctx, id, "Admin"), id, input)
			results <- err
		}(id)
	}
	close(start)
	var succeeded, rejected int
	for range 2 {
		err := <-results
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, admin.ErrLastActiveAdmin):
			rejected++
		default:
			t.Fatalf("concurrent update: %v", err)
		}
	}
	var remaining int64
	if err := db.Model(&model.User{}).Where("is_admin AND deactivated_at IS NULL").Count(&remaining).Error; err != nil {
		t.Fatal(err)
	}
	if succeeded != 1 || rejected != 1 || remaining != 1 {
		t.Fatalf("success=%d rejected=%d remaining=%d", succeeded, rejected, remaining)
	}
}

func TestAuditMigrationPreservesExistingAccounts(t *testing.T) {
	db := testutil.PostgreSQL(t)
	// Simulate the previous nine-table schema and an existing account.
	if err := db.Migrator().DropTable(&model.AuditLog{}); err != nil {
		t.Fatal(err)
	}
	user := model.User{Username: "existing-admin", FirstName: "Existing", PasswordHash: "existing-hash", IsAdmin: true}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := migration.Up(db, time.Now()); err != nil {
			t.Fatalf("upgrade/re-run migration: %v", err)
		}
	}
	var existing model.User
	if err := db.First(&existing, "uuid = ?", user.UUID).Error; err != nil {
		t.Fatal(err)
	}
	if existing.PasswordHash != user.PasswordHash || !existing.IsAdmin {
		t.Fatal("migration changed existing account")
	}
	for _, index := range []string{"idx_audit_actor_cursor", "idx_audit_action_cursor", "idx_audit_target_cursor"} {
		if !db.Migrator().HasIndex(&model.AuditLog{}, index) {
			t.Fatalf("missing audit index %s", index)
		}
	}
	page, err := admin.NewInsightsService(db).ListAuditLogs(context.Background(), admin.AuditFilter{})
	if err != nil || page.Items == nil || len(page.Items) != 0 || page.NextCursor != nil {
		t.Fatalf("empty audit history after migration: %+v, %v", page, err)
	}
}

func TestAdministrationHistoryOverviewAndPagination(t *testing.T) {
	db := testutil.PostgreSQL(t)
	owner := createUser(t, db, "admin", true)
	ctx := audit.WithActor(context.Background(), owner.UUID, "Admin")
	users := admin.NewUserService(db)
	member := createUser(t, db, "teacher", false)
	if err := users.ResetPassword(ctx, member.UUID, "replacement-secret"); err != nil {
		t.Fatal(err)
	}
	csv := "คำนำหน้า,ชื่อ,นามสกุล,username,รหัสผ่านเริ่มต้น\nนาย,Imported,User,imported-user,import-secret\n"
	if _, err := users.ImportUsers(ctx, "users.csv", []byte(csv)); err != nil {
		t.Fatal(err)
	}
	org := admin.NewOrganizationService(db)
	if _, err := org.SetDivisionHead(ctx, "aca", member.UUID); err != nil {
		t.Fatal(err)
	}
	year, err := org.CreateAcademicYear(ctx, admin.CreateAcademicYearInput{Year: 2800})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := org.SetCurrentAcademicYear(ctx, admin.SetCurrentAcademicYearInput{Year: year.Year}); err != nil {
		t.Fatal(err)
	}
	var division model.Division
	if err := db.Where("code = 'aca'").First(&division).Error; err != nil {
		t.Fatal(err)
	}
	topics := topic.NewService(db)
	created, err := topics.Create(ctx, topic.CreateInput{DivisionUUID: division.UUID, CreatedByUUID: owner.UUID,
		Title: "Confidential title", DueDate: "2099-12-31", IsSecret: true,
		Fields: []topic.FieldInput{{Type: model.FieldFile, Label: "Secret field", Required: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	title := "Another secret"
	if _, err := topics.Update(ctx, created.UUID, topic.UpdateInput{Title: &title}); err != nil {
		t.Fatal(err)
	}
	if _, err := topics.SetOpen(ctx, created.UUID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := topics.SetOpen(ctx, created.UUID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := topics.SetOpen(ctx, created.UUID, true); err != nil {
		t.Fatal(err)
	}
	if err := topics.Delete(ctx, created.UUID); err != nil {
		t.Fatal(err)
	}
	page, err := admin.NewInsightsService(db).ListAuditLogs(ctx, admin.AuditFilter{TargetUUID: &created.UUID})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 5 {
		t.Fatalf("topic history after deletion: %d, want 5", len(page.Items))
	}
	for _, event := range page.Items {
		if event.ActorUUID == nil || *event.ActorUUID != owner.UUID {
			t.Fatal("missing verified actor")
		}
		if strings.Contains(string(event.Metadata), "secret") || strings.Contains(string(event.Metadata), "Confidential") {
			t.Fatal("confidential content leaked into audit metadata")
		}
	}
	insights := admin.NewInsightsService(db)
	seen := map[uuid.UUID]bool{}
	filter := admin.AuditFilter{Limit: 2}
	for {
		page, err := insights.ListAuditLogs(ctx, filter)
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range page.Items {
			if seen[event.UUID] {
				t.Fatal("duplicate cursor result")
			}
			seen[event.UUID] = true
			if strings.Contains(string(event.Metadata), "secret") || strings.Contains(string(event.Metadata), "password_hash") {
				t.Fatal("credential leaked into audit metadata")
			}
		}
		if page.NextCursor == nil {
			break
		}
		filter.Before = page.NextCursor
	}
	if len(seen) != 12 {
		t.Fatalf("audit events=%d want 12", len(seen))
	}
	no := false
	if _, err := users.UpdateUser(ctx, member.UUID, admin.UpdateUserInput{IsActive: &no}); err != nil {
		t.Fatal(err)
	}

	// Insert live and trashed file metadata under a separate open topic.
	created, err = topics.Create(ctx, topic.CreateInput{DivisionUUID: division.UUID, CreatedByUUID: owner.UUID,
		Title: "Files", DueDate: "2099-12-31", Fields: []topic.FieldInput{{Type: model.FieldFile, Label: "File"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{model.FileStaged, model.FileAttached, model.FileTrashed} {
		file := model.File{TopicUUID: created.UUID, FieldUUID: created.Fields[0].UUID, UploadedByUUID: owner.UUID,
			ObjectKey: uuid.NewString(), OriginalName: "file.txt", MimeType: "text/plain", SizeBytes: 123, Status: status}
		if err := db.Create(&file).Error; err != nil {
			t.Fatal(err)
		}
	}
	overview, err := insights.Overview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if overview.Users.Total != 3 || overview.Users.Active != 2 || overview.Users.Inactive != 1 || overview.Users.ActiveAdmins != 1 || overview.Topics.Open != 1 || overview.Topics.Total != 1 || overview.Storage.Files != 2 || overview.Storage.Bytes != 246 {
		t.Fatalf("incorrect overview: %+v", overview)
	}
}
