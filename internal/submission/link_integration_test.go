package submission

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/testutil"
	"github.com/FhLk/SDMS-Backend/internal/topic"
	"github.com/google/uuid"
)

func TestLinkDraftAndSubmissionWithoutFileStoragePostgreSQL(t *testing.T) {
	db := testutil.PostgreSQL(t)
	ctx := context.Background()
	user := model.User{Username: "link-teacher", FirstName: "Teacher", PasswordHash: "test"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	var division model.Division
	if err := db.First(&division).Error; err != nil {
		t.Fatal(err)
	}
	assignees := []uuid.UUID{user.ID}
	topics := topic.NewService(db)
	work, err := topics.Create(ctx, topic.CreateInput{
		DivisionID: division.ID, CreatedByID: user.ID, Title: "External evidence", DueDate: "2099-12-31",
		AssigneeIDs: &assignees, Fields: []topic.FieldInput{{Position: 1, Type: model.FieldLink, Label: "Drive link", Required: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// A nil object store proves a link-only flow does not depend on cloud files.
	s := NewService(db, nil)
	input := UpsertInput{TopicID: work.ID, UserID: user.ID, Values: map[string]json.RawMessage{}}
	draft, err := s.SaveDraft(ctx, DraftInput{UpsertInput: input})
	if err != nil || draft.Revision != 1 {
		t.Fatalf("incomplete draft: %+v, %v", draft, err)
	}
	if _, err := s.Upsert(ctx, input); err == nil {
		t.Fatal("required link was not enforced on submit")
	}
	link := "https://drive.google.com/file/d/example/view?usp=sharing&resourcekey=a%2Fb#preview"
	input.Values[work.Fields[0].ID.String()] = marshalNormalized("  " + link + "  ")
	if _, err := s.SaveDraft(ctx, DraftInput{UpsertInput: input, Revision: 1}); err != nil {
		t.Fatal(err)
	}
	draft, err = s.GetDraft(ctx, work.ID, user.ID)
	if err != nil {
		t.Fatal(err)
	}
	var values map[string]string
	if err := json.Unmarshal(draft.Values, &values); err != nil || values[work.Fields[0].ID.String()] != link {
		t.Fatalf("draft link: %s, %v", draft.Values, err)
	}
	if _, err := s.Upsert(ctx, input); err != nil {
		t.Fatal(err)
	}
	detail, err := s.GetMine(ctx, work.ID, user.ID)
	if err != nil || detail.Submission == nil {
		t.Fatalf("get submitted link: %+v, %v", detail, err)
	}
	if err := json.Unmarshal(detail.Submission.Values, &values); err != nil || values[work.Fields[0].ID.String()] != link {
		t.Fatalf("submitted link: %s, %v", detail.Submission.Values, err)
	}
	if draft, err := s.GetDraft(ctx, work.ID, user.ID); err != nil || draft != nil {
		t.Fatalf("submitted draft retained: %+v, %v", draft, err)
	}
	for _, table := range []any{&model.File{}, &model.DraftFile{}} {
		var count int64
		if err := db.Model(table).Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("link created file rows: %d, %v", count, err)
		}
	}
}
