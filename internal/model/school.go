package model

import (
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type School struct {
	ID   uuid.UUID `gorm:"type:uuid;primaryKey" json:"-"`
	Code string    `gorm:"size:50;not null;uniqueIndex;check:chk_schools_code,code ~ '^[a-z0-9_]+$'" json:"code"`
	Name string    `gorm:"size:200;not null" json:"name"`
}

func (s *School) BeforeCreate(_ *gorm.DB) error {
	if s.ID != uuid.Nil {
		return nil
	}
	id, err := uuid.NewV7()
	s.ID = id
	return err
}
