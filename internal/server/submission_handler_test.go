package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/auth"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/submission"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"gorm.io/datatypes"
)

func TestSubmissionHandlerUpsertUsesAuthenticatedUser(t *testing.T) {
	userID := uuid.New()
	topicID := uuid.New()
	fieldID := uuid.New()
	submissionID := uuid.New()
	dueDate := time.Date(2026, time.October, 13, 0, 0, 0, 0, time.UTC)
	submittedAt := time.Date(2026, time.October, 13, 8, 0, 0, 0, time.UTC)
	status := submission.StatusSubmitted
	service := &stubSubmissionService{}
	service.upsert = func(_ context.Context, input submission.UpsertInput) (submission.Detail, error) {
		if input.UserID != userID || input.TopicID != topicID {
			t.Fatalf("upsert identity = %s/%s", input.UserID, input.TopicID)
		}
		if got := string(input.Values[fieldID.String()]); got != `"คำตอบ"` {
			t.Fatalf("value = %s", got)
		}
		return submission.Detail{
			Topic: model.Topic{
				IDModel:      model.IDModel{ID: topicID},
				Division:     model.Division{IDModel: model.IDModel{ID: uuid.New()}, Code: "aca", Name: "ฝ่ายวิชาการ", ShortName: "วิชาการ"},
				AcademicYear: model.AcademicYear{IDModel: model.IDModel{ID: uuid.New()}, Year: 2569},
				Title:        "แบบส่ง",
				DueDate:      dueDate,
				IsOpen:       true,
				Fields: []model.TopicField{{
					IDModel:  model.IDModel{ID: fieldID},
					Position: 1,
					Type:     model.FieldText,
					Label:    "รายละเอียด",
					Required: true,
					Options:  datatypes.JSON([]byte(`[]`)),
				}},
			},
			Submission: &model.Submission{
				IDModel:     model.IDModel{ID: submissionID},
				Values:      datatypes.JSON([]byte(`{"` + fieldID.String() + `":"คำตอบ"}`)),
				SubmittedAt: submittedAt,
				UpdatedAt:   submittedAt,
			},
			Files:  []model.File{},
			Status: &status,
		}, nil
	}

	app := newSubmissionHandlerTestApp(userID, service)
	body := []byte(`{"values":{"` + fieldID.String() + `":"คำตอบ"}}`)
	request := httptest.NewRequest(http.MethodPut, "/topics/"+topicID.String()+"/my-submission", bytes.NewReader(body))
	request.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
	response, err := app.Test(request)
	if err != nil {
		t.Fatalf("app.Test() error = %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.StatusCode)
	}
	var decoded mySubmissionResponse
	decodeSuccessData(t, response, &decoded)
	if decoded.Submission == nil || decoded.Submission.ID != submissionID || decoded.Submission.Status != submission.StatusSubmitted {
		t.Fatalf("submission response = %+v", decoded.Submission)
	}
}

func TestSubmissionHandlerReturnsAllFieldValidationDetails(t *testing.T) {
	userID := uuid.New()
	topicID := uuid.New()
	fieldID := uuid.New()
	service := &stubSubmissionService{
		upsert: func(context.Context, submission.UpsertInput) (submission.Detail, error) {
			return submission.Detail{}, &submission.ValidationError{Fields: []submission.FieldViolation{
				{Field: "values." + fieldID.String(), FieldID: &fieldID, Message: "field is required"},
				{Field: "values.other", Message: "field does not belong to this topic or is hidden"},
			}}
		},
	}
	app := newSubmissionHandlerTestApp(userID, service)
	request := httptest.NewRequest(http.MethodPut, "/topics/"+topicID.String()+"/my-submission", bytes.NewReader([]byte(`{"values":{}}`)))
	request.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
	response, err := app.Test(request)
	if err != nil {
		t.Fatalf("app.Test() error = %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", response.StatusCode)
	}
	var decoded errorResponse
	if err := json.NewDecoder(response.Body).Decode(&decoded); err != nil {
		t.Fatalf("decode error response: %v", err)
	}
	if decoded.Status != http.StatusBadRequest || decoded.Message == "" {
		t.Fatalf("error response = %+v", decoded)
	}
}

func TestSubmissionHandlerMapsNotAssignee(t *testing.T) {
	service := &stubSubmissionService{
		getMine: func(context.Context, uuid.UUID, uuid.UUID) (submission.Detail, error) {
			return submission.Detail{}, submission.ErrNotAssignee
		},
	}
	app := newSubmissionHandlerTestApp(uuid.New(), service)
	request := httptest.NewRequest(http.MethodGet, "/topics/"+uuid.NewString()+"/my-submission", nil)
	response, err := app.Test(request)
	if err != nil {
		t.Fatalf("app.Test() error = %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", response.StatusCode)
	}
	assertErrorResponse(t, response, "FORBIDDEN")
}

func TestSubmissionHandlerListsTopicTableWithFilter(t *testing.T) {
	userID := uuid.New()
	topicID := uuid.New()
	fieldID := uuid.New()
	submissionID := uuid.New()
	service := &stubSubmissionService{
		listTable: func(_ context.Context, gotTopicID uuid.UUID, profile auth.Profile, status string) (submission.TopicTable, error) {
			if gotTopicID != topicID || profile.User.ID != userID || status != "done" {
				t.Fatalf("table input = %s/%s/%q", gotTopicID, profile.User.ID, status)
			}
			return submission.TopicTable{
				Topic: model.Topic{
					IDModel:      model.IDModel{ID: topicID},
					Division:     model.Division{IDModel: model.IDModel{ID: uuid.New()}, Code: "aca"},
					AcademicYear: model.AcademicYear{IDModel: model.IDModel{ID: uuid.New()}, Year: 2569},
					Title:        "ตารางคำตอบ",
					DueDate:      time.Date(2026, time.October, 13, 0, 0, 0, 0, time.UTC),
					Fields: []model.TopicField{{
						IDModel:  model.IDModel{ID: fieldID},
						Position: 1,
						Type:     model.FieldText,
						Label:    "รายละเอียด",
						Required: true,
					}},
					Assignees: []model.TopicAssignee{{UserID: userID}},
				},
				Rows: []submission.TopicTableRow{{
					User:         model.User{IDModel: model.IDModel{ID: userID}, Username: "teacher", FullName: "ครูทดสอบ"},
					SubmissionID: &submissionID,
					Values:       datatypes.JSON([]byte(`{"` + fieldID.String() + `":"ส่งแล้ว"}`)),
					Files:        []model.File{},
					Status:       submission.StatusSubmitted,
				}},
			}, nil
		},
	}
	app := newSubmissionHandlerTestApp(userID, service)
	request := httptest.NewRequest(http.MethodGet, "/topics/"+topicID.String()+"?status=done", nil)
	response, err := app.Test(request)
	if err != nil {
		t.Fatalf("app.Test() error = %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.StatusCode)
	}
	var decoded topicSubmissionTableResponse
	decodeSuccessData(t, response, &decoded)
	if len(decoded.Rows) != 1 || decoded.Rows[0].SubmissionID == nil || *decoded.Rows[0].SubmissionID != submissionID {
		t.Fatalf("table response = %+v", decoded)
	}
	if decoded.Topic.AssigneeIDs != nil {
		t.Fatalf("non-editor response leaked assignee UUIDs: %v", decoded.Topic.AssigneeIDs)
	}
}

func TestSubmissionHandlerIncludesAssigneeIDsForTopicEditor(t *testing.T) {
	userID := uuid.New()
	topicID := uuid.New()
	otherAssigneeID := uuid.New()
	service := &stubSubmissionService{
		listTable: func(_ context.Context, gotTopicID uuid.UUID, profile auth.Profile, status string) (submission.TopicTable, error) {
			if gotTopicID != topicID || profile.User.ID != userID || status != "" {
				t.Fatalf("table input = %s/%s/%q", gotTopicID, profile.User.ID, status)
			}
			return submission.TopicTable{
				Topic: model.Topic{
					IDModel:      model.IDModel{ID: topicID},
					Division:     model.Division{IDModel: model.IDModel{ID: uuid.New()}, Code: "aca"},
					AcademicYear: model.AcademicYear{IDModel: model.IDModel{ID: uuid.New()}, Year: 2569},
					Title:        "หัวข้อที่แก้ไขได้",
					DueDate:      time.Date(2026, time.October, 13, 0, 0, 0, 0, time.UTC),
					CreatedByID:  userID,
					Fields:       []model.TopicField{},
					Assignees: []model.TopicAssignee{
						{UserID: userID},
						{UserID: otherAssigneeID},
					},
				},
				Rows: []submission.TopicTableRow{},
			}, nil
		},
	}
	app := newSubmissionHandlerTestApp(userID, service)
	request := httptest.NewRequest(http.MethodGet, "/topics/"+topicID.String(), nil)
	response, err := app.Test(request)
	if err != nil {
		t.Fatalf("app.Test() error = %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.StatusCode)
	}
	var decoded topicSubmissionTableResponse
	decodeSuccessData(t, response, &decoded)
	if len(decoded.Topic.AssigneeIDs) != 2 {
		t.Fatalf("editor assignee UUIDs = %v, want two", decoded.Topic.AssigneeIDs)
	}
}

func TestSubmissionHandlerPendingNamesForbidden(t *testing.T) {
	service := &stubSubmissionService{
		pendingNames: func(context.Context, uuid.UUID, auth.Profile) ([]model.User, error) {
			return nil, submission.ErrForbidden
		},
	}
	app := newSubmissionHandlerTestApp(uuid.New(), service)
	request := httptest.NewRequest(http.MethodGet, "/topics/"+uuid.NewString()+"/pending-names", nil)
	response, err := app.Test(request)
	if err != nil {
		t.Fatalf("app.Test() error = %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", response.StatusCode)
	}
	assertErrorResponse(t, response, "FORBIDDEN")
}

func newSubmissionHandlerTestApp(userID uuid.UUID, service submissionService) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: handleError})
	app.Use(func(c fiber.Ctx) error {
		c.Locals(authenticatedProfileKey, auth.Profile{User: model.User{IDModel: model.IDModel{ID: userID}}})
		return c.Next()
	})
	handler := submissionHandler{service: service}
	app.Get("/me/pending", handler.listPending)
	app.Get("/topics/:topic_id", handler.listTopicTable)
	app.Get("/topics/:topic_id/my-submission", handler.getMine)
	app.Put("/topics/:topic_id/my-submission", handler.upsert)
	app.Get("/topics/:topic_id/pending-names", handler.listPendingNames)
	return app
}

type stubSubmissionService struct {
	listPending  func(context.Context, uuid.UUID) ([]submission.PendingItem, error)
	getMine      func(context.Context, uuid.UUID, uuid.UUID) (submission.Detail, error)
	upsert       func(context.Context, submission.UpsertInput) (submission.Detail, error)
	listTable    func(context.Context, uuid.UUID, auth.Profile, string) (submission.TopicTable, error)
	pendingNames func(context.Context, uuid.UUID, auth.Profile) ([]model.User, error)
}

func (s *stubSubmissionService) ListPending(ctx context.Context, userID uuid.UUID) ([]submission.PendingItem, error) {
	if s.listPending == nil {
		return nil, errors.New("unexpected ListPending call")
	}
	return s.listPending(ctx, userID)
}

func (s *stubSubmissionService) GetMine(ctx context.Context, topicID, userID uuid.UUID) (submission.Detail, error) {
	if s.getMine == nil {
		return submission.Detail{}, errors.New("unexpected GetMine call")
	}
	return s.getMine(ctx, topicID, userID)
}

func (s *stubSubmissionService) Upsert(ctx context.Context, input submission.UpsertInput) (submission.Detail, error) {
	if s.upsert == nil {
		return submission.Detail{}, errors.New("unexpected Upsert call")
	}
	return s.upsert(ctx, input)
}

func (s *stubSubmissionService) ListTopicTable(ctx context.Context, topicID uuid.UUID, profile auth.Profile, status string) (submission.TopicTable, error) {
	if s.listTable == nil {
		return submission.TopicTable{}, errors.New("unexpected ListTopicTable call")
	}
	return s.listTable(ctx, topicID, profile, status)
}

func (s *stubSubmissionService) ListPendingNames(ctx context.Context, topicID uuid.UUID, profile auth.Profile) ([]model.User, error) {
	if s.pendingNames == nil {
		return nil, errors.New("unexpected ListPendingNames call")
	}
	return s.pendingNames(ctx, topicID, profile)
}
