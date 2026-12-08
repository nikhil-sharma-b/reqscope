package project_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

func TestScenarioStepsCarryTheirOwnRequest(t *testing.T) {
	var got []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"pet-7"}`)
	}))
	defer server.Close()
	root := requestWorkspace(t, server.URL)
	saved := scenarioCase(t, root, "/health")
	steps := []project.ScenarioStep{
		{ID: "create", Name: "Create a pet", Request: &project.RequestDraft{Module: "api", Method: "POST", URL: "/pets", BodyType: "json", Body: `{"name":"Rex"}`}, Extracts: map[string]string{"petId": "/id"}},
		{ID: "read", Name: "Read it", Request: &project.RequestDraft{Module: "api", Method: "GET", URL: "/pets/{{petId}}"}, Bindings: map[string]project.ScenarioBinding{"petId": {StepID: "create", Extract: "petId"}}},
		{ID: "health", CaseID: saved.ID},
	}
	s := scenarioSave(t, root, steps, false)
	report, err := project.RunScenario(context.Background(), root, "staging", s.ID, project.ScenarioOptions{SendOptions: project.SendOptions{Interactive: true}})
	if err != nil || !report.Successful {
		t.Fatalf("%+v %v", report, err)
	}
	if strings.Join(got, ",") != "POST /pets,GET /pets/pet-7,GET /health" {
		t.Fatalf("sent %v", got)
	}
	if report.Steps[0].CaseID != "" || report.Steps[0].CaseRevision == "" || report.Steps[2].CaseID != saved.ID {
		t.Fatalf("steps %+v", report.Steps)
	}
}

func TestScenarioStepNeedsOneRequest(t *testing.T) {
	id := uuid.NewString()
	for name, step := range map[string]project.ScenarioStep{
		"neither":      {ID: "a"},
		"both":         {ID: "a", CaseID: id, Name: "A", Request: &project.RequestDraft{Module: "api", Method: "GET", URL: "/"}},
		"no name":      {ID: "a", Request: &project.RequestDraft{Module: "api", Method: "GET", URL: "/"}},
		"no target":    {ID: "a", Name: "A", Request: &project.RequestDraft{Method: "GET"}},
		"literal auth": {ID: "a", Name: "A", Request: &project.RequestDraft{Module: "api", Method: "GET", URL: "/", Headers: []project.RequestField{{Name: "Authorization", Value: "Bearer abc"}}}},
	} {
		if err := project.ValidateScenario(project.Scenario{ID: uuid.NewString(), Name: "S", Steps: []project.ScenarioStep{step}}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
