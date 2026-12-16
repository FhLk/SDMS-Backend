package model

import (
	"testing"

	"github.com/google/uuid"
)

func TestIDModelGeneratesOrderedVersion7Keys(t *testing.T) {
	var first User
	var second User
	if err := first.BeforeCreate(nil); err != nil {
		t.Fatalf("generate first UUID: %v", err)
	}
	if err := second.BeforeCreate(nil); err != nil {
		t.Fatalf("generate second UUID: %v", err)
	}

	if first.ID.Version() != 7 || second.ID.Version() != 7 {
		t.Fatalf("UUID versions = (%d, %d), want version 7", first.ID.Version(), second.ID.Version())
	}
	if first.ID.String() >= second.ID.String() {
		t.Fatalf("UUIDs are not ordered: %s >= %s", first.ID, second.ID)
	}
}

func TestIDModelPreservesSuppliedKey(t *testing.T) {
	want := uuid.MustParse("0199d16f-4f09-7c20-8cc7-e8c3363ea1b0")
	model := IDModel{ID: want}
	if err := model.BeforeCreate(nil); err != nil {
		t.Fatalf("BeforeCreate() error = %v", err)
	}
	if model.ID != want {
		t.Fatalf("UUID = %s, want supplied UUID %s", model.ID, want)
	}
}

func TestUserUsesAccountsTable(t *testing.T) {
	if got, want := (User{}).TableName(), "accounts"; got != want {
		t.Fatalf("User.TableName() = %q, want %q", got, want)
	}
}
