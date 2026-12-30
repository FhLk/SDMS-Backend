// Package audit records administrative changes in the caller's transaction.
package audit

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/tenant"
	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

type actorKey struct{}
type actor struct {
	ID   uuid.UUID `gorm:"column:uuid"`
	Name string
}

// WithActor must receive the identity from authentication, never request data.
func WithActor(ctx context.Context, id uuid.UUID, name string) context.Context {
	return context.WithValue(ctx, actorKey{}, actor{ID: id, Name: name})
}

// Record accepts only metadata explicitly selected by the service. Passwords,
// session tokens, file contents and submission answers must never be passed.
// A missing actor denotes a system/CLI operation.
func Record(tx *gorm.DB, action, resource string, target uuid.UUID, metadata any) error {
	payload := []byte(`{}`)
	if metadata != nil {
		var err error
		payload, err = json.Marshal(metadata)
		if err != nil {
			return fmt.Errorf("encode audit metadata: %w", err)
		}
	}
	event := model.AuditLog{SchoolID: tenant.School(tx), Action: action, Resource: resource, ActorName: "system", Metadata: datatypes.JSON(payload)}
	if target != uuid.Nil {
		event.TargetID = &target
	}
	if identity, ok := tx.Statement.Context.Value(actorKey{}).(actor); ok && identity.ID != uuid.Nil {
		event.ActorID = &identity.ID
		event.ActorName = identity.Name
	}
	if err := tx.Create(&event).Error; err != nil {
		return fmt.Errorf("record audit event: %w", err)
	}
	return nil
}
