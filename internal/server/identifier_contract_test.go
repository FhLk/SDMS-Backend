package server

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/FhLk/SDMS-Backend/internal/notification"
	"github.com/FhLk/SDMS-Backend/internal/submission"
	"github.com/google/uuid"
	"gopkg.in/yaml.v3"
)

func TestIdentifiersUseProcessNamesOnTheWire(t *testing.T) {
	id := uuid.New()
	for _, test := range []struct {
		name  string
		value any
		key   string
	}{
		{"topic", topicResponse{ID: id}, "topic_id"},
		{"field", topicFieldResponse{ID: id}, "field_id"},
		{"upload", uploadResponse{ID: id}, "file_id"},
		{"attached file", submissionFileResponse{ID: id}, "file_id"},
		{"submission", mySubmissionItemResponse{ID: id, Values: json.RawMessage(`{}`)}, "submission_id"},
		{"user", meResponse{ID: id}, "user_id"},
		{"division", divisionResponse{ID: id}, "division_id"},
		{"academic year", academicYearResponse{ID: id}, "academic_year_id"},
		{"draft", submission.Draft{ID: id, Values: json.RawMessage(`{}`)}, "draft_id"},
		{"notification", notification.Item{ID: id}, "notification_id"},
		{"audit", model.AuditLog{ID: id}, "audit_id"},
	} {
		t.Run(test.name, func(t *testing.T) {
			encoded, err := json.Marshal(test.value)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]any
			if err := json.Unmarshal(encoded, &fields); err != nil {
				t.Fatal(err)
			}
			if fields[test.key] != id.String() {
				t.Fatalf("missing %s: %s", test.key, encoded)
			}
			for key := range fields {
				if key == "id" || strings.Contains(key, "uuid") {
					t.Fatalf("ambiguous identifier %q: %s", key, encoded)
				}
			}
		})
	}
}

func TestOpenAPIPathIdentifiersMatchTheirParameters(t *testing.T) {
	content, err := os.ReadFile("openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	type reference struct {
		Ref string `yaml:"$ref"`
	}
	var document struct {
		Paths      map[string]map[string]yaml.Node `yaml:"paths"`
		Components struct {
			Parameters map[string]struct {
				Name string `yaml:"name"`
				In   string `yaml:"in"`
			} `yaml:"parameters"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(content, &document); err != nil {
		t.Fatal(err)
	}
	for path, methods := range document.Paths {
		if strings.Contains(path, "{uuid}") {
			t.Errorf("ambiguous route: %s", path)
		}
		for method, node := range methods {
			var parameters []reference
			if method == "parameters" {
				if err := node.Decode(&parameters); err != nil {
					t.Fatal(err)
				}
			} else {
				var operation struct {
					Parameters []reference `yaml:"parameters"`
				}
				if err := node.Decode(&operation); err != nil {
					t.Fatal(err)
				}
				parameters = operation.Parameters
			}
			for _, reference := range parameters {
				parameter := document.Components.Parameters[strings.TrimPrefix(reference.Ref, "#/components/parameters/")]
				if parameter.In == "path" && !strings.Contains(path, "{"+parameter.Name+"}") {
					t.Errorf("%s %s references mismatched path parameter %q", method, path, parameter.Name)
				}
			}
		}
	}
	for _, route := range New().GetRoutes() {
		if strings.Contains(route.Path, ":uuid") {
			t.Errorf("ambiguous runtime route: %s", route.Path)
		}
	}
}
