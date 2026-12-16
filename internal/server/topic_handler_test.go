package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/admin"
	"github.com/FhLk/SDMS-Backend/internal/auth"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/topic"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"gorm.io/datatypes"
)

type fakeTopicService struct {
	create             func(context.Context, topic.CreateInput) (model.Topic, error)
	get                func(context.Context, uuid.UUID) (model.Topic, error)
	update             func(context.Context, uuid.UUID, topic.UpdateInput) (model.Topic, error)
	setOpen            func(context.Context, uuid.UUID, bool) (model.Topic, error)
	delete             func(context.Context, uuid.UUID) error
	listDivisions      func(context.Context) ([]model.Division, error)
	listDivisionTopics func(context.Context, string, *int16, uuid.UUID) (topic.DivisionTopics, error)
}

func (f fakeTopicService) Create(ctx context.Context, input topic.CreateInput) (model.Topic, error) {
	return f.create(ctx, input)
}

func (f fakeTopicService) Get(ctx context.Context, topicID uuid.UUID) (model.Topic, error) {
	if f.get == nil {
		return model.Topic{}, nil
	}
	return f.get(ctx, topicID)
}

func (f fakeTopicService) Update(ctx context.Context, topicID uuid.UUID, input topic.UpdateInput) (model.Topic, error) {
	if f.update == nil {
		return model.Topic{}, nil
	}
	return f.update(ctx, topicID, input)
}

func (f fakeTopicService) SetOpen(ctx context.Context, topicID uuid.UUID, open bool) (model.Topic, error) {
	if f.setOpen == nil {
		return model.Topic{}, nil
	}
	return f.setOpen(ctx, topicID, open)
}

func (f fakeTopicService) Delete(ctx context.Context, topicID uuid.UUID) error {
	if f.delete == nil {
		return nil
	}
	return f.delete(ctx, topicID)
}

func (f fakeTopicService) ListDivisions(ctx context.Context) ([]model.Division, error) {
	if f.listDivisions == nil {
		return []model.Division{}, nil
	}
	return f.listDivisions(ctx)
}

func (f fakeTopicService) ListDivisionTopics(ctx context.Context, code string, year *int16, userID uuid.UUID) (topic.DivisionTopics, error) {
	if f.listDivisionTopics == nil {
		return topic.DivisionTopics{}, nil
	}
	return f.listDivisionTopics(ctx, code, year, userID)
}

func TestCreateTopicRequiresDivisionHeadOrAdmin(t *testing.T) {
	called := false
	service := fakeTopicService{
		create: func(context.Context, topic.CreateInput) (model.Topic, error) {
			called = true
			return model.Topic{}, nil
		},
	}
	app, divisionID := topicTestApp(service)
	body := validCreateTopicBody(divisionID)
	tests := []struct {
		name       string
		token      string
		wantStatus int
		wantCode   string
	}{
		{name: "missing session", wantStatus: http.StatusUnauthorized, wantCode: "UNAUTHORIZED"},
		{name: "teacher", token: "teacher-session", wantStatus: http.StatusForbidden, wantCode: "FORBIDDEN"},
		{name: "head of another division", token: "other-head-session", wantStatus: http.StatusForbidden, wantCode: "FORBIDDEN"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := topicRequest("/api/topics", tt.token, body)
			res, err := app.Test(req)
			if err != nil {
				t.Fatalf("app.Test() error = %v", err)
			}
			defer res.Body.Close()
			if got := res.StatusCode; got != tt.wantStatus {
				t.Fatalf("status = %d, want %d", got, tt.wantStatus)
			}
			assertErrorResponse(t, res, tt.wantCode)
		})
	}
	if called {
		t.Fatal("topic service was called before authorization")
	}
}

func TestDivisionHeadCreatesTopic(t *testing.T) {
	var received topic.CreateInput
	service := fakeTopicService{
		create: func(_ context.Context, input topic.CreateInput) (model.Topic, error) {
			received = input
			return createdTopicFixture(input), nil
		},
	}
	app, divisionID := topicTestApp(service)
	assigneeOneID := uuid.MustParse("0199d6d0-bec9-7aa0-b2d8-96dc6fb30007")
	assigneeTwoID := uuid.MustParse("0199d6d0-bec9-7aa0-b2d8-96dc6fb30008")
	body := `{
		"division_id":"` + divisionID.String() + `",
		"title":"รายงานประจำเดือน",
		"due_date":"2026-10-31",
		"is_secret":true,
		"assignee_ids":["` + assigneeOneID.String() + `","` + assigneeTwoID.String() + `"],
		"fields":[
			{"position":2,"type":"choice","label":"ระดับชั้น","options":["ม.1","ม.2"]},
			{"position":1,"type":"text","label":"ชื่อกิจกรรม","required":false}
		]
	}`
	req := topicRequest("/api/topics", "head-session", body)

	res, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test() error = %v", err)
	}
	defer res.Body.Close()
	if got, want := res.StatusCode, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d", got, want)
	}
	if received.DivisionID != divisionID || received.Title != "รายงานประจำเดือน" || !received.IsSecret {
		t.Fatalf("Create input = %+v", received)
	}
	if len(received.Fields) != 2 || !received.Fields[0].Required || received.Fields[1].Required {
		t.Fatalf("required defaults = %+v, want default true then explicit false", received.Fields)
	}
	if received.AssigneeIDs == nil || len(*received.AssigneeIDs) != 2 || (*received.AssigneeIDs)[0] != assigneeOneID {
		t.Fatalf("assignee UUIDs = %+v", received.AssigneeIDs)
	}

	var response topicResponse
	decodeSuccessData(t, res, &response)
	if response.Division.ID != divisionID || response.AcademicYear.Year != 2569 || response.Semester != 1 {
		t.Fatalf("period/division response = %+v", response)
	}
	if response.DueDate != "2026-10-31" || !response.IsOpen || !response.IsSecret || response.AssigneeCount != 2 {
		t.Fatalf("topic response = %+v", response)
	}
	if len(response.AssigneeIDs) != 2 || response.AssigneeIDs[0] != assigneeOneID || response.AssigneeIDs[1] != assigneeTwoID {
		t.Fatalf("assignee UUID response = %v", response.AssigneeIDs)
	}
	if len(response.Fields) != 2 || response.Fields[0].Position != 1 || len(response.Fields[1].Options) != 2 {
		t.Fatalf("fields response = %+v", response.Fields)
	}
}

func TestAdminCreatesTopicForAnyDivision(t *testing.T) {
	called := false
	service := fakeTopicService{
		create: func(_ context.Context, input topic.CreateInput) (model.Topic, error) {
			called = true
			return createdTopicFixture(input), nil
		},
	}
	app, divisionID := topicTestApp(service)
	req := topicRequest("/api/topics", "admin-session", validCreateTopicBody(divisionID))

	res, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test() error = %v", err)
	}
	defer res.Body.Close()
	if got, want := res.StatusCode, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d", got, want)
	}
	if !called {
		t.Fatal("admin request did not reach topic service")
	}
}

func TestSubmissionTopicResponseOmitsAssigneeIDs(t *testing.T) {
	value := createdTopicFixture(topic.CreateInput{
		DivisionID: uuid.MustParse("0199d6d0-bec9-7aa0-b2d8-96dc6fb30001"),
	})
	response, err := newTopicResponse(value)
	if err != nil {
		t.Fatalf("newTopicResponse() error = %v", err)
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		t.Fatalf("marshal response: %v", err)
	}
	var body map[string]any
	if err := json.Unmarshal(encoded, &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if _, exists := body["assignee_ids"]; exists {
		t.Fatalf("submission topic response leaked assignee UUIDs: %s", encoded)
	}
}

func TestCreateTopicValidationReturnsFieldPath(t *testing.T) {
	service := fakeTopicService{
		create: func(context.Context, topic.CreateInput) (model.Topic, error) {
			return model.Topic{}, &admin.ValidationError{
				Field:   "fields[1].options",
				Message: "choice field requires at least two options",
			}
		},
	}
	app, divisionID := topicTestApp(service)
	req := topicRequest("/api/topics", "admin-session", validCreateTopicBody(divisionID))

	res, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test() error = %v", err)
	}
	defer res.Body.Close()
	if got, want := res.StatusCode, http.StatusBadRequest; got != want {
		t.Fatalf("status = %d, want %d", got, want)
	}
	assertErrorResponse(t, res, "VALIDATION_ERROR")
}

func TestCreateTopicRejectsDivisionWithoutAssignees(t *testing.T) {
	service := fakeTopicService{
		create: func(context.Context, topic.CreateInput) (model.Topic, error) {
			return model.Topic{}, topic.ErrNoEligibleAssignees
		},
	}
	app, divisionID := topicTestApp(service)
	req := topicRequest("/api/topics", "admin-session", validCreateTopicBody(divisionID))

	res, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test() error = %v", err)
	}
	defer res.Body.Close()
	if got, want := res.StatusCode, http.StatusConflict; got != want {
		t.Fatalf("status = %d, want %d", got, want)
	}
	assertErrorResponse(t, res, "TOPIC_HAS_NO_ASSIGNEES")
}

func topicTestApp(service topicService) (*fiber.App, uuid.UUID) {
	divisionID := uuid.MustParse("0199d6d0-bec9-7aa0-b2d8-96dc6fb30001")
	otherDivisionID := uuid.MustParse("0199d6d0-bec9-7aa0-b2d8-96dc6fb30002")
	adminID := uuid.MustParse("0199d6d0-bec9-7aa0-b2d8-96dc6fb30003")
	headID := uuid.MustParse("0199d6d0-bec9-7aa0-b2d8-96dc6fb30004")
	teacherID := uuid.MustParse("0199d6d0-bec9-7aa0-b2d8-96dc6fb30005")
	creatorID := uuid.MustParse("0199d6d0-bec9-7aa0-b2d8-96dc6fb30006")
	authService := fakeAuthService{
		currentUser: func(_ context.Context, token string) (auth.Profile, error) {
			switch token {
			case "admin-session":
				return auth.Profile{User: model.User{IDModel: model.IDModel{ID: adminID}, IsAdmin: true}}, nil
			case "head-session":
				return auth.Profile{
					User:          model.User{IDModel: model.IDModel{ID: headID}},
					HeadDivisions: []model.Division{{IDModel: model.IDModel{ID: divisionID}}},
				}, nil
			case "other-head-session":
				return auth.Profile{
					User:          model.User{IDModel: model.IDModel{ID: headID}},
					HeadDivisions: []model.Division{{IDModel: model.IDModel{ID: otherDivisionID}}},
				}, nil
			case "teacher-session":
				return auth.Profile{User: model.User{IDModel: model.IDModel{ID: teacherID}}}, nil
			case "creator-session":
				return auth.Profile{User: model.User{IDModel: model.IDModel{ID: creatorID}}}, nil
			default:
				return auth.Profile{}, auth.ErrUnauthenticated
			}
		},
	}
	return New(Dependencies{Auth: authService, AuthConfig: testAuthConfig(), Topics: service}), divisionID
}

func validCreateTopicBody(divisionID uuid.UUID) string {
	return `{"division_id":"` + divisionID.String() + `","title":"หัวข้อ","due_date":"2026-10-31","fields":[{"type":"text","label":"รายละเอียด"}]}`
}

func topicRequest(target, token, body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.AddCookie(&http.Cookie{Name: "sdms_session", Value: token})
	}
	return req
}

func createdTopicFixture(input topic.CreateInput) model.Topic {
	topicID := uuid.MustParse("0199d6d0-bec9-7aa0-b2d8-96dc6fb40001")
	yearID := uuid.MustParse("0199d6d0-bec9-7aa0-b2d8-96dc6fb40002")
	fieldOneID := uuid.MustParse("0199d6d0-bec9-7aa0-b2d8-96dc6fb40003")
	fieldTwoID := uuid.MustParse("0199d6d0-bec9-7aa0-b2d8-96dc6fb40004")
	now := time.Date(2026, time.October, 13, 8, 0, 0, 0, time.UTC)
	assigneeIDs := []uuid.UUID{
		uuid.MustParse("0199d6d0-bec9-7aa0-b2d8-96dc6fb30007"),
		uuid.MustParse("0199d6d0-bec9-7aa0-b2d8-96dc6fb30008"),
	}
	if input.AssigneeIDs != nil {
		assigneeIDs = append([]uuid.UUID(nil), (*input.AssigneeIDs)...)
	}
	assignees := make([]model.TopicAssignee, 0, len(assigneeIDs))
	for _, userID := range assigneeIDs {
		assignees = append(assignees, model.TopicAssignee{UserID: userID})
	}
	return model.Topic{
		IDModel:        model.IDModel{ID: topicID},
		DivisionID:     input.DivisionID,
		AcademicYearID: yearID,
		Semester:       1,
		Title:          input.Title,
		DueDate:        time.Date(2026, time.October, 31, 0, 0, 0, 0, time.UTC),
		IsOpen:         true,
		IsSecret:       input.IsSecret,
		CreatedByID:    input.CreatedByID,
		CreatedAt:      now,
		UpdatedAt:      now,
		Division: model.Division{
			IDModel:   model.IDModel{ID: input.DivisionID},
			Code:      "aca",
			Name:      "ฝ่ายวิชาการ",
			ShortName: "วิชาการ",
		},
		AcademicYear: model.AcademicYear{IDModel: model.IDModel{ID: yearID}, Year: 2569},
		Fields: []model.TopicField{
			{IDModel: model.IDModel{ID: fieldOneID}, Position: 1, Type: model.FieldText, Label: "ชื่อกิจกรรม", Required: false, Options: datatypes.JSON([]byte(`[]`))},
			{IDModel: model.IDModel{ID: fieldTwoID}, Position: 2, Type: model.FieldChoice, Label: "ระดับชั้น", Required: true, Options: datatypes.JSON([]byte(`["ม.1","ม.2"]`))},
		},
		Assignees: assignees,
	}
}
