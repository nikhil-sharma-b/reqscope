package tui_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

// petWorkspace has two saved requests: one that creates a pet and one that
// reads it back with {{petId}}.
func petWorkspace(t *testing.T, url string) (root string, add, find project.CaseResource) {
	t.Helper()
	root = workspace(t, url, "staging", true)
	add = saveCase(t, root, "Add a pet", project.RequestDraft{Module: "api", Method: "POST", URL: "/pets"})
	find = saveCase(t, root, "Find pet", project.RequestDraft{Module: "api", Method: "GET", URL: "/pets/{{petId}}", Variables: map[string]string{"petId": "0"}})
	return root, add, find
}

func TestScenarioBuiltByKeysReorderedAndChecked(t *testing.T) {
	root, add, find := petWorkspace(t, "http://127.0.0.1:1")
	m := newModel(t, root, 160, 50)
	press(m, "3")
	wantScreen(t, m, "No scenarios yet", "New scenario…")
	press(m, "enter")
	typeText(m, "Adopt a pet")
	press(m, "enter")
	// Naming opens the picker straight away.
	wantScreen(t, m, "Add step", "Pick a saved request", "GET /pets/{{petId}}")
	moveTo(t, m, "Find pet")
	press(m, "enter")
	wantScreen(t, m, "Adopt a pet", "1 step", "Find pet", "Saved")
	press(m, "enter")
	wantScreen(t, m, "It runs after step 1")
	moveTo(t, m, "Add a pet")
	press(m, "enter")
	wantScreen(t, m, "2 steps")

	// Step 2 passes petId, which step 1 uses before it is set.
	press(m, "g")
	moveTo(t, m, "Add a pet")
	press(m, "enter")
	wantScreen(t, m, "Pass to later steps", "{{name}}")
	typeText(m, "petId")
	press(m, "tab")
	typeText(m, "$.id")
	press(m, "enter")
	wantScreen(t, m, "sets  petId ← $.id", "uses  petId", "set by step 2 from $.id · used by 1")

	press(m, ":")
	moveTo(t, m, "Check")
	press(m, "enter")
	wantScreen(t, m, "can't run yet", "1 problem", "Step 1 uses petId, but no earlier step sets it", "Move step 1 below step 2")
	press(m, "esc")

	// alt ↑ picks the step up and moves it; the row says its values resolve.
	moveTo(t, m, "Add a pet")
	press(m, "alt+up")
	wantScreen(t, m, "Moving step 2 · Add a pet", "place step")
	press(m, "down")
	wantScreen(t, m, "Here step 1 would use petId before it is set")
	press(m, "up")
	wantScreen(t, m, "uses  petId ✓")
	press(m, "enter")
	rejectScreen(t, m, "Moving step")

	saved := scenarioByName(t, root, "Adopt a pet")
	if len(saved.Steps) != 2 || saved.Steps[0].CaseID != add.ID || saved.Steps[1].CaseID != find.ID {
		t.Fatalf("%+v", saved.Steps)
	}
	if b := saved.Steps[1].Bindings["petId"]; b.StepID != saved.Steps[0].ID || b.Extract != "petId" || saved.Steps[0].Extracts["petId"] != "/id" {
		t.Fatalf("%+v", saved.Steps)
	}
	press(m, ":")
	moveTo(t, m, "Check")
	press(m, "enter")
	wantScreen(t, m, "✓ Adopt a pet is ready to run", "Every value is set before it is used")
}

func scenarioByName(t *testing.T, root, name string) project.Scenario {
	t.Helper()
	items, err := project.Scenarios(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range items {
		if s.Name == name {
			return s.Scenario
		}
	}
	t.Fatalf("no scenario %q in %+v", name, items)
	return project.Scenario{}
}

func TestScenarioRowsShowStepsAndLastResultAt80x24(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/pets" {
			w.WriteHeader(500)
		}
		io.WriteString(w, `{"id":"7"}`)
	}))
	defer server.Close()
	root, add, find := petWorkspace(t, server.URL)
	find.Validation = map[string]any{"assertions": []any{map[string]any{"kind": "status-equals", "value": 200}}}
	if _, err := project.SaveCase(root, find.Case, find.Revision, false); err != nil {
		t.Fatal(err)
	}
	save := func(name string, steps ...project.ScenarioStep) project.ScenarioResource {
		s, err := project.SaveScenario(root, project.Scenario{ID: uuid.NewString(), Name: name, Steps: steps}, "", false)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	passed := save("Adopt", project.ScenarioStep{ID: "add", CaseID: add.ID})
	failed := save("Broken", project.ScenarioStep{ID: "add", CaseID: add.ID}, project.ScenarioStep{ID: "find", CaseID: find.ID})
	save("Unrun", project.ScenarioStep{ID: "add", CaseID: add.ID})
	for _, s := range []project.ScenarioResource{passed, failed} {
		project.RunScenario(context.Background(), root, "staging", s.ID, project.ScenarioOptions{})
	}
	m := newModel(t, root, 80, 24)
	press(m, "3")
	wantScreen(t, m, "Adopt", "1 step", "✓ passed", "Broken", "2 steps", "✕ step 2 failed", "Unrun", "not run",
		"POST", "/pets", "Add a pet", "runs every step in order")
	for _, line := range []string{"enter open steps", "s run"} {
		wantScreen(t, m, line)
	}
}

func TestScenarioDeleteIsAChoiceWithKeepSelected(t *testing.T) {
	root, add, _ := petWorkspace(t, "http://127.0.0.1:1")
	s, _ := project.SaveScenario(root, project.Scenario{ID: uuid.NewString(), Name: "Adopt", Steps: []project.ScenarioStep{{ID: "add", CaseID: add.ID}}}, "", false)
	m := newModel(t, root, 160, 50)
	press(m, "3", "d")
	if _, err := project.GetScenario(root, s.ID); err != nil {
		t.Fatal("a single letter deleted the scenario")
	}
	press(m, ":")
	wantScreen(t, m, "Run", "Edit steps…", "Check", "Duplicate", "Delete…")
	moveTo(t, m, "Delete…")
	press(m, "enter")
	wantScreen(t, m, "Delete “Adopt”?")
	if !selected(m, "Keep Adopt") {
		t.Fatalf("Keep is not selected:\n%s", screen(m))
	}
	press(m, "enter")
	if _, err := project.GetScenario(root, s.ID); err != nil {
		t.Fatal("Keep deleted the scenario")
	}
	press(m, ":")
	moveTo(t, m, "Delete…")
	press(m, "enter", "down", "enter")
	if _, err := project.GetScenario(root, s.ID); err == nil {
		t.Fatal("not deleted")
	}
	wantScreen(t, m, "No scenarios yet")
}
