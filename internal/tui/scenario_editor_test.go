package tui_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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
	wantScreen(t, m, "Add step", "Pick what the step sends", "saved request · GET /pets/{{petId}}")
	typeText(m, "add a pet")
	press(m, "enter")
	wantScreen(t, m, "Adopt a pet", "1 step", "Add a pet", "Saved")
	press(m, "enter")
	wantScreen(t, m, "It runs after step 1")
	typeText(m, "find pet")
	press(m, "enter")
	wantScreen(t, m, "2 steps")

	// Step 2 fills petId from step 1; nothing has run, so it's typed.
	press(m, "g", "j", "enter")
	wantScreen(t, m, "Step 2 · Find pet", "Fill a field from an earlier step…", "Copy the request into this scenario")
	press(m, "enter")
	wantScreen(t, m, "Which field gets a value from an earlier step?", "petId")
	press(m, "enter")
	wantScreen(t, m, "doesn't know yet what the earlier steps get back")
	moveTo(t, m, "Type where it is in the response…")
	press(m, "enter")
	wantScreen(t, m, "Which value goes in petId?", "Step 1 · Add a pet")
	typeText(m, "id")
	press(m, "enter", "enter")
	wantScreen(t, m, "passes  petId ← id", "uses  petId", "from step 1's id · used by step 2")

	// alt ↓ picks step 1 up; below step 2 it would be used before it's set.
	press(m, "g")
	press(m, "alt+down")
	wantScreen(t, m, "Moving step 1 · Add a pet", "place step", "Here step 1 would use petId before it is set")
	press(m, "enter")
	press(m, ":")
	moveTo(t, m, "Check")
	press(m, "enter")
	wantScreen(t, m, "can't run yet", "1 problem", "Step 1 uses petId, but no earlier step sets it", "Move step 1 below step 2")
	press(m, "esc")
	moveTo(t, m, "Add a pet")
	press(m, "alt+up")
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

const petSpec = `openapi: 3.0.3
info: {title: Pets, version: '1'}
paths:
  /pets:
    post:
      summary: Add a pet
      requestBody: {content: {application/json: {schema: {type: object, properties: {name: {type: string}}}}}}
      responses: {'201': {description: Created, content: {application/json: {schema: {type: object, properties: {id: {type: string, example: pet-1}, name: {type: string}}}}}}}
  /orders:
    post:
      summary: Order food
      requestBody: {content: {application/json: {schema: {type: object, properties: {quantity: {type: integer}, petId: {type: string}}}}}}
      responses: {'201': {description: Created}}
  /pets/{petId}:
    get:
      summary: Read a pet
      parameters: [{name: petId, in: path, required: true, schema: {type: string}}]
      responses: {'200': {description: OK}}
`

func TestScenarioStepFromAnEndpointNeedsNoSavedRequest(t *testing.T) {
	root := workspace(t, "http://127.0.0.1:1", "staging", true)
	file := filepath.Join(t.TempDir(), "pets.yaml")
	os.WriteFile(file, []byte(petSpec), 0600)
	spec, err := project.ImportSpecification(root, file, false)
	if err != nil {
		t.Fatal(err)
	}
	m := newModel(t, root, 160, 50)
	press(m, "3", "enter")
	typeText(m, "Adopt")
	press(m, "enter")
	wantScreen(t, m, "Add step", "POST    /pets", "Add a pet", "GET     /pets/{petId}", "Read a pet")
	typeText(m, "read")
	press(m, "enter")
	wantScreen(t, m, "1 step", "Read a pet", "/pets/{petId}")
	saved := scenarioByName(t, root, "Adopt")
	if st := saved.Steps[0]; st.CaseID != "" || st.Request == nil || st.Name != "Read a pet" || st.Request.EndpointID == "" {
		t.Fatalf("%+v", saved.Steps)
	}
	if cases, _ := project.Cases(root); len(cases) != 0 {
		t.Fatalf("a saved request was made: %+v", cases)
	}

	// Its request opens in the request screen; changes go into the scenario.
	press(m, "g", "enter")
	wantScreen(t, m, "Edit the request", "kept in this scenario")
	press(m, "enter")
	wantScreen(t, m, "step 1 of Adopt", "kept in Adopt", "petId")
	moveTo(t, m, "required")
	press(m, "enter")
	typeText(m, "7")
	press(m, "enter")
	if st := scenarioByName(t, root, "Adopt").Steps[0]; st.Request.Path["petId"] != "7" {
		t.Fatalf("change not kept: %+v", st.Request)
	}
	press(m, "esc")
	wantScreen(t, m, "Adopt", "1 step", "Add step…", "Steps run top to bottom")
	_ = spec
}

func TestScenarioSuggestsPassingIDsWithoutPathsOrNames(t *testing.T) {
	var got []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.URL.Path+" "+string(b))
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"pet-7","name":"Rex"}`)
	}))
	defer server.Close()
	root := workspace(t, server.URL, "staging", true)
	file := filepath.Join(t.TempDir(), "pets.yaml")
	os.WriteFile(file, []byte(petSpec), 0600)
	spec, err := project.ImportSpecification(root, file, false)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := project.Load(root)
	e, _ := s.Resolve("staging")
	e.BaseURLs[spec.ModuleID] = server.URL
	project.SaveEnvironment(root, e.Environment, e.Revision, false, false)
	review, _ := project.ReviewAccess(root, "staging")
	project.ApproveAccess(root, review)

	m := newModel(t, root, 160, 50)
	press(m, "3", "enter")
	typeText(m, "Adopt")
	press(m, "enter")
	typeText(m, "add a pet")
	press(m, "enter", "enter")
	typeText(m, "read a pet")
	press(m, "enter", "enter")
	typeText(m, "order food")
	press(m, "enter")
	wantScreen(t, m, "3 steps")

	// Before any run the contract says step 1 gives an id.
	press(m, "g", "j", "enter")
	wantScreen(t, m, "Use id from step 1 for {petId} in the path", "suggested")
	if !selected(m, "Use id from step 1 for {petId} in the path") {
		t.Fatalf("the suggestion is not first:\n%s", screen(m))
	}
	press(m, "enter")
	wantScreen(t, m, "Step 2 now uses id from step 1 for {petId} in the path", "passes  petId ← id", "uses  petId")
	press(m, "j", "enter")
	wantScreen(t, m, "Use id from step 1 for petId in the body")
	press(m, "enter")

	saved := scenarioByName(t, root, "Adopt")
	if saved.Steps[0].Extracts["petId"] != "/id" || saved.Steps[1].Request.Path["petId"] != "{{petId}}" || saved.Steps[1].Bindings["petId"].StepID != saved.Steps[0].ID {
		t.Fatalf("%+v", saved.Steps)
	}
	if body := saved.Steps[2].Request.Body; !strings.Contains(body, `"petId": "{{petId}}"`) || !strings.Contains(body, `"quantity": 0`) {
		t.Fatalf("body %q", body)
	}
	if _, err := project.RunScenario(context.Background(), root, "staging", saved.ID, project.ScenarioOptions{SendOptions: project.SendOptions{Interactive: true}}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || !strings.HasPrefix(got[1], "GET /pets/pet-7") || !strings.Contains(got[2], `"petId": "pet-7"`) {
		t.Fatalf("sent %q", got)
	}

	// After a run the values are the ones it got back.
	m = newModel(t, root, 160, 50)
	press(m, "3", "enter", "g", "j", "enter")
	moveTo(t, m, "Fill a field from an earlier step…")
	press(m, "enter")
	typeText(m, "petId")
	press(m, "enter")
	wantScreen(t, m, "Which value goes in {petId} in the path?", "pet-7 · step 1 Add a pet")
	rejectScreen(t, m, "contract's examples")

	// The step's request says where petId comes from instead of warning.
	m = newModel(t, root, 160, 50)
	press(m, "3", "enter", "g", "j", "enter")
	moveTo(t, m, "Edit the request")
	press(m, "enter")
	wantScreen(t, m, "/pets/{{petId}}", "← from step 1's id when the scenario runs")
	rejectScreen(t, m, "is not set", "%7B")
}
