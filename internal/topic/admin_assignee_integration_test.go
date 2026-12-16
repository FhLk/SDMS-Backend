package topic_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/admin"
	"github.com/FhLk/SDMS-Backend/internal/auth"
	"github.com/FhLk/SDMS-Backend/internal/home"
	"github.com/FhLk/SDMS-Backend/internal/migration"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/submission"
	"github.com/FhLk/SDMS-Backend/internal/testutil"
	"github.com/FhLk/SDMS-Backend/internal/topic"
	"github.com/FhLk/SDMS-Backend/internal/upload"
	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

type adminAssigneeFixture struct {
	db       *gorm.DB
	users    []model.User
	division model.Division
}

func newAdminAssigneeFixture(t *testing.T) adminAssigneeFixture {
	t.Helper()
	db := testutil.PostgreSQL(t)
	users := []model.User{
		{Username: "admin", FirstName: "Administrator", PasswordHash: "hash", IsAdmin: true},
		{Username: "teacher", FirstName: "Teacher", PasswordHash: "hash"},
		{Username: "executive", FirstName: "Executive", PasswordHash: "hash", IsExec: true},
		{Username: "admin-executive", FirstName: "Administrator executive", PasswordHash: "hash", IsAdmin: true, IsExec: true},
	}
	if err := db.Create(&users).Error; err != nil {
		t.Fatal(err)
	}
	var division model.Division
	if err := db.Order("sort_order").First(&division).Error; err != nil {
		t.Fatal(err)
	}
	return adminAssigneeFixture{db: db, users: users, division: division}
}

func (f adminAssigneeFixture) createTopic(t *testing.T, title string) model.Topic {
	t.Helper()
	created, err := topic.NewService(f.db).Create(context.Background(), topic.CreateInput{
		DivisionUUID: f.division.UUID, CreatedByUUID: f.users[0].UUID,
		Title: title, DueDate: "2099-12-31",
		Fields: []topic.FieldInput{{Type: model.FieldFile, Label: "Evidence"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return created
}

func TestAdminAssigneeRulesPostgreSQL(t *testing.T) {
	f := newAdminAssigneeFixture(t)
	created := f.createTopic(t, "Default assignments")
	if len(created.Assignees) != 2 {
		t.Fatalf("default assignments = %+v, want teacher and executive", created.Assignees)
	}
	for _, assigned := range created.Assignees {
		if assigned.UserUUID != f.users[1].UUID && assigned.UserUUID != f.users[2].UUID {
			t.Fatalf("administrator was automatically assigned: %+v", assigned)
		}
	}

	service := topic.NewService(f.db)
	for _, administrator := range []model.User{f.users[0], f.users[3]} {
		selected := []uuid.UUID{f.users[1].UUID, administrator.UUID}
		_, err := service.Create(context.Background(), topic.CreateInput{
			DivisionUUID: f.division.UUID, CreatedByUUID: f.users[0].UUID,
			Title: "Rejected assignment", DueDate: "2099-12-31",
			Fields: []topic.FieldInput{{Type: model.FieldText, Label: "Answer"}}, AssigneeUUIDs: &selected,
		})
		var validation *admin.ValidationError
		if !errors.As(err, &validation) || validation.Field != "assignee_uuids[1]" {
			t.Fatalf("explicit admin assignment error = %v", err)
		}
		_, err = service.Update(context.Background(), created.UUID, topic.UpdateInput{AssigneeUUIDs: &selected})
		if !errors.As(err, &validation) || validation.Field != "assignee_uuids[1]" {
			t.Fatalf("add admin assignment error = %v", err)
		}
	}
	var rejectedCount int64
	if err := f.db.Model(&model.Topic{}).Where("title = ?", "Rejected assignment").Count(&rejectedCount).Error; err != nil || rejectedCount != 0 {
		t.Fatalf("rejected topic must roll back: count=%d, err=%v", rejectedCount, err)
	}
	unchanged, err := service.Get(context.Background(), created.UUID)
	if err != nil || len(unchanged.Assignees) != 2 {
		t.Fatalf("rejected update changed assignments: %+v, %v", unchanged.Assignees, err)
	}
}

func TestAdminCannotSubmitLegacyAssignmentPostgreSQL(t *testing.T) {
	f := newAdminAssigneeFixture(t)
	created := f.createTopic(t, "Legacy administrator assignment")
	administrator := f.users[0]
	if err := f.db.Create(&model.TopicAssignee{TopicUUID: created.UUID, UserUUID: administrator.UUID}).Error; err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	submissions := submission.NewService(f.db, nil)
	if _, err := submissions.GetMine(ctx, created.UUID, administrator.UUID); !errors.Is(err, submission.ErrNotAssignee) {
		t.Fatalf("admin submission form error = %v", err)
	}
	if _, err := submissions.Upsert(ctx, submission.UpsertInput{
		TopicUUID: created.UUID, UserUUID: administrator.UUID, Values: map[string]json.RawMessage{},
	}); !errors.Is(err, submission.ErrNotAssignee) {
		t.Fatalf("admin submission error = %v", err)
	}
	if _, err := upload.NewService(f.db, nil, time.Hour).Upload(ctx, upload.UploadInput{
		TopicUUID: created.UUID, FieldUUID: created.Fields[0].UUID, UploadedByUUID: administrator.UUID,
		OriginalName: "test.txt", SizeHint: 4, Content: bytes.NewBufferString("test"),
	}); !errors.Is(err, upload.ErrNotAssignee) {
		t.Fatalf("admin upload must be rejected before accessing storage: %v", err)
	}
	pending, err := submissions.ListPending(ctx, administrator.UUID)
	if err != nil || len(pending) != 0 {
		t.Fatalf("admin pending tasks = %+v, %v", pending, err)
	}
	dashboard, err := home.NewService(f.db).Get(ctx, auth.Profile{User: administrator})
	if err != nil || dashboard.Personal.Counts.RequiredCount != 0 || len(dashboard.Personal.PendingTopics) != 0 {
		t.Fatalf("admin personal dashboard = %+v, %v", dashboard.Personal, err)
	}
}

func TestAdminAssignmentCleanupPostgreSQL(t *testing.T) {
	f := newAdminAssigneeFixture(t)
	pending := f.createTopic(t, "Open pending")
	submitted := f.createTopic(t, "Open submitted")
	closed := f.createTopic(t, "Closed snapshot")
	if _, err := topic.NewService(f.db).SetOpen(context.Background(), closed.UUID, false); err != nil {
		t.Fatal(err)
	}
	for _, item := range []model.Topic{pending, submitted, closed} {
		if err := f.db.Create(&model.TopicAssignee{TopicUUID: item.UUID, UserUUID: f.users[0].UUID}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, user := range []model.User{f.users[0], f.users[1]} {
		if err := f.db.Create(&model.Submission{
			TopicUUID: submitted.UUID, UserUUID: user.UUID, Values: datatypes.JSON(`{}`), SubmittedAt: time.Now(),
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := migration.Up(f.db, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	assertAssignments := func(userUUID uuid.UUID) {
		t.Helper()
		var assignments []model.TopicAssignee
		if err := f.db.Where("user_uuid = ?", userUUID).Find(&assignments).Error; err != nil {
			t.Fatal(err)
		}
		if len(assignments) != 2 {
			t.Fatalf("assignments = %+v, want submitted and closed snapshots", assignments)
		}
		for _, assigned := range assignments {
			if assigned.TopicUUID != submitted.UUID && assigned.TopicUUID != closed.UUID {
				t.Fatalf("administrator still has pending assignment: %+v", assigned)
			}
		}
	}
	assertAssignments(f.users[0].UUID)
	yes := true
	if _, err := admin.NewUserService(f.db).UpdateUser(context.Background(), f.users[1].UUID, admin.UpdateUserInput{IsAdmin: &yes}); err != nil {
		t.Fatal(err)
	}
	assertAssignments(f.users[1].UUID)
	var submissionCount int64
	if err := f.db.Model(&model.Submission{}).Count(&submissionCount).Error; err != nil || submissionCount != 2 {
		t.Fatalf("existing submissions must survive cleanup: count=%d, err=%v", submissionCount, err)
	}
}
