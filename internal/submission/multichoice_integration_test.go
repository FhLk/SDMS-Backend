package submission

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/FhLk/SDMS-Backend/internal/auth"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/testutil"
	"github.com/FhLk/SDMS-Backend/internal/topic"
	"github.com/google/uuid"
)

func TestMultiChoiceDraftSubmissionAndTablePostgreSQL(t *testing.T) {
	db := testutil.PostgreSQL(t)
	ctx := context.Background()
	user := model.User{Username: "multi-teacher", FirstName: "Teacher", PasswordHash: "test"}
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
		DivisionID: division.ID, CreatedByID: user.ID, Title: "วิชาที่สอน", DueDate: "2099-12-31",
		AssigneeIDs: &assignees, Fields: []topic.FieldInput{
			{Type: model.FieldMultiChoice, Label: "วิชา", Required: true, Options: []string{"ไทย", "อังกฤษ"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	field := work.Fields[0]
	fields := []topic.UpdateFieldInput{{
		ID: field.ID, Type: field.Type, Label: field.Label, Options: []string{"ไทย", "อังกฤษ", " คณิตศาสตร์ "},
	}}
	if _, err := topics.Update(ctx, work.ID, topic.UpdateInput{Fields: &fields}); err != nil {
		t.Fatal(err)
	}

	s := NewService(db, nil)
	key := field.ID.String()
	input := UpsertInput{TopicID: work.ID, UserID: user.ID, Values: map[string]json.RawMessage{key: json.RawMessage(`[]`)}}
	draft, err := s.SaveDraft(ctx, DraftInput{UpsertInput: input})
	if err != nil {
		t.Fatal(err)
	}
	var invalid *ValidationError
	if _, err := s.Upsert(ctx, input); !errors.As(err, &invalid) {
		t.Fatalf("empty required multichoice on submission: %v", err)
	}
	input.Values[key] = json.RawMessage(`["ไทย","ไทย"]`)
	if _, err := s.SaveDraft(ctx, DraftInput{UpsertInput: input, Revision: draft.Revision}); !errors.As(err, &invalid) {
		t.Fatalf("duplicate draft selection: %v", err)
	}
	assertSelections := func(raw []byte, want ...string) {
		t.Helper()
		var values map[string][]string
		if err := json.Unmarshal(raw, &values); err != nil || !slices.Equal(values[key], want) {
			t.Fatalf("values = %s, want %v, err = %v", raw, want, err)
		}
	}
	input.Values[key] = json.RawMessage(`[" คณิตศาสตร์ ", "ไทย"]`)
	if _, err := s.SaveDraft(ctx, DraftInput{UpsertInput: input, Revision: draft.Revision}); err != nil {
		t.Fatal(err)
	}
	draft, err = s.GetDraft(ctx, work.ID, user.ID)
	if err != nil || draft == nil {
		t.Fatalf("get draft: %+v, %v", draft, err)
	}
	assertSelections(draft.Values, "คณิตศาสตร์", "ไทย")
	if _, err := s.Upsert(ctx, input); err != nil {
		t.Fatal(err)
	}
	detail, err := s.GetMine(ctx, work.ID, user.ID)
	if err != nil || detail.Submission == nil || len(detail.Files) != 0 {
		t.Fatalf("get submission: %+v, %v", detail, err)
	}
	assertSelections(detail.Submission.Values, "คณิตศาสตร์", "ไทย")
	table, err := s.ListTopicTable(ctx, work.ID, auth.Profile{User: user}, "done")
	if err != nil || len(table.Rows) != 1 {
		t.Fatalf("get table: %+v, %v", table, err)
	}
	assertSelections(table.Rows[0].Values, "คณิตศาสตร์", "ไทย")
	input.Values[key] = json.RawMessage(`["อังกฤษ"]`)
	edited, err := s.Upsert(ctx, input)
	if err != nil || edited.Submission == nil {
		t.Fatalf("edit submission: %+v, %v", edited, err)
	}
	assertSelections(edited.Submission.Values, "อังกฤษ")
}
