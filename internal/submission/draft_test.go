package submission

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/testutil"
	"github.com/FhLk/SDMS-Backend/internal/topic"
	"github.com/google/uuid"
	"sync"
	"testing"
)

func TestDraftConcurrentSaveAndAssignmentRemovalWithPostgreSQL(t *testing.T) {
	db := testutil.PostgreSQL(t)
	ctx := context.Background()
	users := []model.User{{Username: "teacher-one", FirstName: "One", PasswordHash: "test"}, {Username: "teacher-two", FirstName: "Two", PasswordHash: "test"}}
	if err := db.Create(&users).Error; err != nil {
		t.Fatal(err)
	}
	var division model.Division
	if err := db.First(&division).Error; err != nil {
		t.Fatal(err)
	}
	assignees := []uuid.UUID{users[0].UUID, users[1].UUID}
	topics := topic.NewService(db)
	work, err := topics.Create(ctx, topic.CreateInput{DivisionUUID: division.UUID, CreatedByUUID: users[0].UUID, Title: "Draft test", DueDate: "2099-12-31", AssigneeUUIDs: &assignees, Fields: []topic.FieldInput{{Position: 1, Type: model.FieldText, Label: "Required", Required: true}, {Position: 2, Type: model.FieldNum, Label: "Required number", Required: true}}})
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(db, nil)
	input := DraftInput{UpsertInput: UpsertInput{TopicUUID: work.UUID, UserUUID: users[0].UUID, Values: map[string]json.RawMessage{work.Fields[0].UUID.String(): json.RawMessage(`"partial"`)}}}
	draft, err := s.SaveDraft(ctx, input)
	if err != nil || draft.Revision != 1 {
		t.Fatalf("initial draft %v %v", draft, err)
	}
	var count int64
	if err := db.Model(&model.Submission{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("draft counted as submission")
	}
	input.Revision = 1
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := s.SaveDraft(ctx, input); results <- err }()
	}
	wg.Wait()
	close(results)
	success, conflict := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, ErrDraftConflict) {
			conflict++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatalf("concurrent save: %d success %d conflict", success, conflict)
	}
	draft, err = s.GetDraft(ctx, work.UUID, users[0].UUID)
	if err != nil || draft.Revision != 2 {
		t.Fatalf("latest draft: %v %v", draft, err)
	}
	input.Revision = 2
	input.Values = map[string]json.RawMessage{work.Fields[1].UUID.String(): json.RawMessage(`"not a number"`)}
	if _, err = s.SaveDraft(ctx, input); err == nil {
		t.Fatal("invalid supplied value accepted")
	}
	remaining := []uuid.UUID{users[1].UUID}
	if _, err := topics.Update(ctx, work.UUID, topic.UpdateInput{AssigneeUUIDs: &remaining}); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.SubmissionDraft{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("removed assignment retained draft")
	}
	if _, err := s.GetDraft(ctx, work.UUID, users[0].UUID); !errors.Is(err, ErrNotAssignee) {
		t.Fatalf("revoked draft access: %v", err)
	}
	if _, err := s.SaveDraft(ctx, input); !errors.Is(err, ErrNotAssignee) {
		t.Fatalf("revoked draft write: %v", err)
	}
	input.UserUUID = users[1].UUID
	input.Revision = 0
	input.Values = map[string]json.RawMessage{}
	if _, err := s.SaveDraft(ctx, input); err != nil {
		t.Fatal(err)
	}
	if _, err := topics.SetOpen(ctx, work.UUID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetDraft(ctx, work.UUID, users[1].UUID); err != nil {
		t.Fatal("closed draft not readable")
	}
	if err := s.DeleteDraft(ctx, work.UUID, users[1].UUID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteDraft(ctx, work.UUID, users[1].UUID); err != nil {
		t.Fatal("discard is not idempotent")
	}
}
