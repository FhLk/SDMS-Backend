package server

import (
	"encoding/json"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/apperror"
	"github.com/FhLk/SDMS-Backend/internal/authorization"
	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/submission"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type topicSubmissionUserResponse struct {
	ID        uuid.UUID `json:"user_id"`
	Username  string    `json:"username"`
	Prefix    string    `json:"prefix"`
	FirstName string    `json:"first_name"`
	LastName  string    `json:"last_name"`
	FullName  string    `json:"full_name"`
}

type submissionUserResponse struct {
	topicSubmissionUserResponse
	AvatarURL *string `json:"avatar_url"`
}

func newSubmissionUserResponse(user model.User) submissionUserResponse {
	return submissionUserResponse{newTopicSubmissionUserResponse(user), userAvatarURL(user)}
}

type topicSubmissionRowResponse struct {
	User         submissionUserResponse   `json:"user"`
	SubmissionID *uuid.UUID               `json:"submission_id"`
	Values       json.RawMessage          `json:"values"`
	Files        []submissionFileResponse `json:"files"`
	Status       string                   `json:"status"`
	SubmittedAt  *time.Time               `json:"submitted_at"`
	UpdatedAt    *time.Time               `json:"updated_at"`
}

type topicSubmissionTableResponse struct {
	Topic topicResponse                `json:"topic"`
	Rows  []topicSubmissionRowResponse `json:"rows"`
}

// listTopicTable คืนตารางคำตอบตาม scope ที่ service คำนวณจาก profile และ policy กลาง.
func (h submissionHandler) listTopicTable(c fiber.Ctx) error {
	if h.service == nil {
		return apperror.New(fiber.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "Submission service unavailable")
	}
	profile, ok := authenticatedProfile(c)
	if !ok {
		return apperror.New(fiber.StatusUnauthorized, "UNAUTHORIZED", "Authentication required")
	}
	topicID, err := parseTopicID(c)
	if err != nil {
		return err
	}
	table, err := h.service.ListTopicTable(c.Context(), topicID, profile, c.Query("status"))
	if err != nil {
		return mapSubmissionError(err)
	}
	response, err := newTopicSubmissionTableResponse(table, authorization.CanEditTopic(profile, table.Topic))
	if err != nil {
		return apperror.Wrap(fiber.StatusInternalServerError, "INTERNAL_SERVER_ERROR", "Internal server error", err)
	}
	return ResponseSuccess(c, response)
}

// listPendingNames ใช้สำหรับคัดลอกรายชื่อคนที่ยังไม่ส่ง และ service จะตรวจ
// สิทธิ์ผู้บริหารหรือสิทธิ์แก้หัวข้อก่อน query รายชื่อทุกครั้ง.
func (h submissionHandler) listPendingNames(c fiber.Ctx) error {
	if h.service == nil {
		return apperror.New(fiber.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "Submission service unavailable")
	}
	profile, ok := authenticatedProfile(c)
	if !ok {
		return apperror.New(fiber.StatusUnauthorized, "UNAUTHORIZED", "Authentication required")
	}
	topicID, err := parseTopicID(c)
	if err != nil {
		return err
	}
	users, err := h.service.ListPendingNames(c.Context(), topicID, profile)
	if err != nil {
		return mapSubmissionError(err)
	}
	response := make([]topicSubmissionUserResponse, 0, len(users))
	for _, user := range users {
		response = append(response, newTopicSubmissionUserResponse(user))
	}
	return ResponseSuccess(c, response)
}

func newTopicSubmissionTableResponse(table submission.TopicTable, includeAssigneeIDs bool) (topicSubmissionTableResponse, error) {
	var topicValue topicResponse
	var err error
	if includeAssigneeIDs {
		topicValue, err = newManagedTopicResponse(table.Topic)
	} else {
		topicValue, err = newTopicResponse(table.Topic)
	}
	if err != nil {
		return topicSubmissionTableResponse{}, err
	}
	rows := make([]topicSubmissionRowResponse, 0, len(table.Rows))
	for _, row := range table.Rows {
		files := make([]submissionFileResponse, 0, len(row.Files))
		for _, file := range row.Files {
			files = append(files, newSubmissionFileResponse(file))
		}
		rows = append(rows, topicSubmissionRowResponse{
			User:         newSubmissionUserResponse(row.User),
			SubmissionID: row.SubmissionID,
			Values:       json.RawMessage(row.Values),
			Files:        files,
			Status:       row.Status,
			SubmittedAt:  row.SubmittedAt,
			UpdatedAt:    row.UpdatedAt,
		})
	}
	return topicSubmissionTableResponse{Topic: topicValue, Rows: rows}, nil
}

func newTopicSubmissionUserResponse(user model.User) topicSubmissionUserResponse {
	return topicSubmissionUserResponse{
		ID:        user.ID,
		Username:  user.Username,
		Prefix:    user.Prefix,
		FirstName: user.FirstName,
		LastName:  user.LastName,
		FullName:  user.DisplayName(),
	}
}

func newSubmissionFileResponse(file model.File) submissionFileResponse {
	return submissionFileResponse{
		ID:           file.ID,
		FieldID:      file.FieldID,
		OriginalName: file.OriginalName,
		MimeType:     file.MimeType,
		SizeBytes:    file.SizeBytes,
		Position:     file.Position,
	}
}
