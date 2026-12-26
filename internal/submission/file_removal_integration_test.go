package submission

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/testutil"
	"github.com/FhLk/SDMS-Backend/internal/topic"
	"github.com/FhLk/SDMS-Backend/internal/upload"
	"github.com/google/uuid"
)

func TestRemovedFilesStayRemovedAfterReloadPostgreSQL(t *testing.T) {
	db := testutil.PostgreSQL(t)
	ctx := context.Background()
	user := model.User{Username: "file-removal", FirstName: "Teacher", PasswordHash: "test"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	var division model.Division
	if err := db.First(&division).Error; err != nil {
		t.Fatal(err)
	}
	store, err := upload.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	uploads := upload.NewService(db, store, time.Hour)
	service := NewService(db, store)
	for _, empty := range []string{"[]", "null", "omitted"} {
		t.Run(empty, func(t *testing.T) {
			assignees := []uuid.UUID{user.ID}
			work, err := topic.NewService(db).Create(ctx, topic.CreateInput{
				DivisionID: division.ID, CreatedByID: user.ID, Title: "Remove files " + empty, DueDate: "2099-12-31",
				AssigneeIDs: &assignees, Fields: []topic.FieldInput{{Position: 1, Type: model.FieldFile, Label: "Evidence", Required: false}},
			})
			if err != nil {
				t.Fatal(err)
			}
			fieldID := work.Fields[0].ID
			files := make([]model.File, 2)
			for index := range files {
				files[index], err = uploads.Upload(ctx, upload.UploadInput{TopicID: work.ID, FieldID: fieldID, UploadedByID: user.ID,
					OriginalName: "evidence.txt", MimeType: "text/plain", SizeHint: 8, Content: strings.NewReader("evidence")})
				if err != nil {
					t.Fatal(err)
				}
			}
			input := UpsertInput{TopicID: work.ID, UserID: user.ID, Values: map[string]json.RawMessage{
				fieldID.String(): marshalNormalized([]string{files[0].ID.String(), files[1].ID.String()}),
			}}
			first, err := service.Upsert(ctx, input)
			if err != nil {
				t.Fatal(err)
			}
			input.Values[fieldID.String()] = marshalNormalized([]string{files[1].ID.String()})
			if empty == "[]" {
				// Fail the metadata update after the delete was queued. Neither
				// the job nor the edited answer should survive the rollback.
				if err := db.Exec("ALTER TABLE files ADD CONSTRAINT reject_removal CHECK (status <> 'trashed') NOT VALID").Error; err != nil {
					t.Fatal(err)
				}
				if _, err := service.Upsert(ctx, input); err == nil {
					t.Fatal("expected file status update failure")
				}
				if err := db.Exec("ALTER TABLE files DROP CONSTRAINT reject_removal").Error; err != nil {
					t.Fatal(err)
				}
				if n, err := uploads.CleanupDeletions(ctx); err != nil || n != 0 {
					t.Fatalf("rollback leaked a deletion: %d, %v", n, err)
				}
				reloaded, err := service.GetMine(ctx, work.ID, user.ID)
				if err != nil || len(reloaded.Files) != 2 || string(reloaded.Submission.Values) != string(first.Submission.Values) {
					t.Fatalf("rollback changed the submission: %+v, %v", reloaded, err)
				}
				for _, file := range files {
					content, err := store.Open(ctx, file.ObjectKey)
					if err != nil {
						t.Fatalf("rollback lost the original object: %v", err)
					}
					content.Close()
				}
			}
			if _, err := service.Upsert(ctx, input); err != nil {
				t.Fatal(err)
			}
			reloaded, err := service.GetMine(ctx, work.ID, user.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(reloaded.Files) != 1 || reloaded.Files[0].ID != files[1].ID {
				t.Fatalf("removed file reappeared: %+v", reloaded.Files)
			}
			if content, err := store.Open(ctx, files[0].ObjectKey); err == nil {
				content.Close()
				t.Fatal("removed object still exists")
			}
			content, err := store.Open(ctx, files[1].ObjectKey)
			if err != nil {
				t.Fatalf("retained file disappeared: %v", err)
			}
			content.Close()
			if empty == "omitted" {
				delete(input.Values, fieldID.String())
			} else {
				input.Values[fieldID.String()] = json.RawMessage(empty)
			}
			if _, err := service.Upsert(ctx, input); err != nil {
				t.Fatal(err)
			}
			reloaded, err = service.GetMine(ctx, work.ID, user.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(reloaded.Files) != 0 || reloaded.Submission.ID != first.Submission.ID || !reloaded.Submission.SubmittedAt.Equal(first.Submission.SubmittedAt) {
				t.Fatalf("cleared submission did not persist: %+v", reloaded)
			}
			var values map[string]json.RawMessage
			if err := json.Unmarshal(reloaded.Submission.Values, &values); err != nil {
				t.Fatal(err)
			}
			if _, exists := values[fieldID.String()]; exists {
				t.Fatalf("removed file IDs remain in values: %s", reloaded.Submission.Values)
			}
			for _, file := range files {
				assertFileState(t, db, file.ID, model.FileTrashed, &first.Submission.ID)
				if content, err := store.Open(ctx, file.ObjectKey); err == nil {
					content.Close()
					t.Fatal("cleared object still exists")
				}
			}
		})
	}
}
