// Package school provisions schools from the operator CLI only.
package school

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/FhLk/SDMS-Backend/internal/admin"
	"github.com/FhLk/SDMS-Backend/internal/migration"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/tenant"
	"gorm.io/gorm"
)

type Input struct {
	Code, Name     string
	Year, Semester int
	Admin          admin.CreateInput
}

var codePattern = regexp.MustCompile("^[a-z0-9_]{1,50}$")

func Create(ctx context.Context, db *gorm.DB, in Input) (model.School, error) {
	s := model.School{Code: strings.TrimSpace(in.Code), Name: strings.TrimSpace(in.Name)}
	if !codePattern.MatchString(s.Code) || s.Code == "main" || s.Name == "" || utf8.RuneCountInString(s.Name) > 200 {
		return model.School{}, errors.New("invalid school name or code (main is reserved)")
	}
	year, semester := migration.CurrentAcademicPeriod(time.Now())
	if in.Year == 0 {
		in.Year = int(year)
	}
	if in.Semester == 0 {
		in.Semester = int(semester)
	}
	if in.Year < 2400 || in.Year > 3000 || in.Semester < 1 || in.Semester > 2 {
		return model.School{}, errors.New("invalid academic year or semester")
	}
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&s).Error; err != nil {
			return err
		}
		if err := migration.SeedDivisions(tx, s.ID); err != nil {
			return err
		}
		if err := tx.Create(&model.AcademicYear{SchoolID: s.ID, Year: int16(in.Year), CurrentSemester: int16(in.Semester), IsCurrent: true}).Error; err != nil {
			return err
		}
		_, err := admin.Create(tenant.WithSchool(ctx, s.ID), tx, in.Admin)
		return err
	})
	if err != nil {
		return model.School{}, err
	}
	return s, nil
}
