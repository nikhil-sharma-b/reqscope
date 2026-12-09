package tui_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
	"github.com/nikhil-sharma-b/reqscope/internal/tui"
)

// savedUnder saves a request under the endpoint "METHOD path" of the
// draft petstore, with change applied to it first.
func savedUnder(t *testing.T, root, endpoint, name string, change func(*project.Case)) project.CaseResource {
	t.Helper()
	specs, err := project.Specifications(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range specs {
		for _, ep := range s.Endpoints {
			if ep.Method+" "+ep.Path != endpoint {
				continue
			}
			r, _ := project.EndpointDraft(ep)
			c := project.Case{ID: uuid.NewString(), Name: name, Request: r}
			if change != nil {
				change(&c)
			}
			saved, err := project.SaveCase(root, c, "", false)
			if err != nil {
				t.Fatal(err)
			}
			return saved
		}
	}
	t.Fatalf("no endpoint %s", endpoint)
	return project.CaseResource{}
}

func lastLine(m *tui.Model) string {
	lines := strings.Split(strings.TrimRight(screen(m), "\n"), "\n")
	return lines[len(lines)-1]
}

func caseCount(t *testing.T, root string) int {
	t.Helper()
	cases, err := project.Cases(root)
	if err != nil {
		t.Fatal(err)
	}
	return len(cases)
}

// recorder answers every request with status and remembers the paths asked
// for.
type recorder struct {
	mu    sync.Mutex
	paths []string
}

func (r *recorder) server(t *testing.T, status int) *httptest.Server {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		r.paths = append(r.paths, req.URL.Path)
		r.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		w.Write([]byte(`{"id":42,"name":"Biscuit","status":"pending"}`))
	}))
	t.Cleanup(s.Close)
	return s
}

func (r *recorder) sent() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.paths...)
}

func TestSaveNamesTheRequestInTheRequestLine(t *testing.T) {
	var rec recorder
	root, _ := draftWorkspace(t, rec.server(t, 200).URL)
	m := newModel(t, root, 140, 40)
	openGetPet(t, m)
	press(m, "enter")
	typeText(m, "42")
	press(m, "enter")
	// S3: the request's : menu offers saving first.
	press(m, ":")
	wantScreen(t, m, "GET /pets/42", "Unsaved request from the contract", "Save request…", "adds it under its endpoint", "Reset to contract")
	if !selected(m, "Save request…") {
		t.Fatalf("save is not selected:\n%s", screen(m))
	}
	// R21: naming happens in the request line's state slot.
	press(m, "enter")
	wantScreen(t, m, "name:", "Name this request", "Saving keeps this request under", "GET /pets/{petId} in Endpoints.", "enter save", "esc cancel")
	press(m, "ctrl+u")
	typeText(m, "get pet 42")
	press(m, "enter")
	// R22: the request line then names the saved request.
	wantScreen(t, m, "saved · get pet 42", "saved under GET /pets/{petId}", "✓ Saved")
	if n := caseCount(t, root); n != 1 {
		t.Fatalf("%d saved requests", n)
	}
	press(m, "esc")
	wantScreen(t, m, "get pet 42", "not run")

	// S5: a name taken under the same endpoint is an inline error.
	openGetPet(t, m)
	press(m, "ctrl+s", "ctrl+u")
	typeText(m, "Get Pet 42")
	press(m, "enter")
	wantScreen(t, m, "Get Pet 42", "✕ already used for GET /pets/{petId}", "Names are unique per endpoint. Pick another name.")
	if n := caseCount(t, root); n != 1 {
		t.Fatalf("a taken name was saved: %d saved requests", n)
	}
	// Typing clears the error; esc gives up naming and saves nothing.
	press(m, "backspace")
	rejectScreen(t, m, "already used")
	press(m, "esc")
	rejectScreen(t, m, "Name this request")
	wantScreen(t, m, "unsaved")
	if n := caseCount(t, root); n != 1 {
		t.Fatalf("%d saved requests", n)
	}
	// The same name under another endpoint is fine.
	press(m, "esc", "g")
	moveTo(t, m, "Add a pet")
	press(m, "enter", "ctrl+s", "ctrl+u")
	typeText(m, "get pet 42")
	press(m, "enter")
	wantScreen(t, m, "saved · get pet 42")
	if n := caseCount(t, root); n != 2 {
		t.Fatalf("%d saved requests", n)
	}
}

func TestSavedRequestRunsAsSavedFromEndpoints(t *testing.T) {
	var rec recorder
	root, _ := draftWorkspace(t, rec.server(t, 200).URL)
	savedUnder(t, root, "GET /pets/{petId}", "Pending pet", func(c *project.Case) {
		c.Request.Path["petId"] = "7"
		c.Validation = map[string]any{"assertions": []any{
			map[string]any{"kind": "status-equals", "value": 200},
			map[string]any{"kind": "json-equals", "pointer": "/status", "value": "available"},
		}}
	})
	m := newModel(t, root, 140, 40)
	moveTo(t, m, "Pending pet")
	wantScreen(t, m, "not run", "enter open request", "s run", ": actions")
	// S11: s runs it as saved without leaving Endpoints.
	press(m, "s")
	if got := rec.sent(); len(got) != 1 || got[0] != "/v2/pets/7" {
		t.Fatalf("sent %v", got)
	}
	wantScreen(t, m, "Endpoints", "✕ 1 check")
	rejectScreen(t, m, "Response ·")
	if !selected(m, "Pending pet") {
		t.Fatalf("selection moved:\n%s", screen(m))
	}
	// The hint bar says which check failed.
	if bar := lastLine(m); !strings.Contains(bar, "✕ Pending pet: /status = available failed") {
		t.Fatalf("hint bar lacks the failed check: %q", bar)
	}
}

func TestSavedRequestActionsDuplicateSelectsTheCopy(t *testing.T) {
	var rec recorder
	root, _ := draftWorkspace(t, rec.server(t, 200).URL)
	c := savedUnder(t, root, "GET /pets/{petId}", "Available pets only", nil)
	m := newModel(t, root, 140, 40)
	moveTo(t, m, "Available pets only")
	// S9: the saved request's actions are in its : menu.
	press(m, ":")
	wantScreen(t, m, "Available pets only", "GET /pets/{petId}", "cases/"+c.ID+".yaml", "Run", "Duplicate", "Delete…")
	if !selected(m, "Run") {
		t.Fatalf("run is not selected:\n%s", screen(m))
	}
	moveTo(t, m, "Duplicate")
	press(m, "enter")
	// S12: the copy is selected under the same endpoint.
	wantScreen(t, m, "✓ Duplicated as Available pets only (2)")
	if !selected(m, "Available pets only (2)") {
		t.Fatalf("copy is not selected:\n%s", screen(m))
	}
	cases, _ := project.Cases(root)
	if len(cases) != 2 || cases[1].Name != "Available pets only (2)" || cases[1].Request.EndpointID != c.Request.EndpointID {
		t.Fatalf("%+v", cases)
	}
	// Duplicating the original again picks the next free name.
	moveTo(t, m, "Available pets only ")
	press(m, ":")
	moveTo(t, m, "Duplicate")
	press(m, "enter")
	wantScreen(t, m, "✓ Duplicated as Available pets only (3)")
}

func TestDeleteNamesWhatIsLostAndKeepsByDefault(t *testing.T) {
	var rec recorder
	root, _ := draftWorkspace(t, rec.server(t, 200).URL)
	c := savedUnder(t, root, "GET /pets/{petId}", "Available pets only", func(c *project.Case) {
		c.Validation = map[string]any{"assertions": []any{map[string]any{"kind": "status-equals", "value": 200}}}
		c.ComparisonIgnore = project.IgnoreRules{JSONPointers: []string{"/updatedAt"}, Headers: []string{"Date"}}
	})
	m := newModel(t, root, 140, 40)
	moveTo(t, m, "Available pets only")
	press(m, ":")
	moveTo(t, m, "Delete…")
	press(m, "enter")
	// S10: what goes is named, and Keep is selected.
	wantScreen(t, m, "Delete Available pets only?", "This removes:", "cases/"+c.ID+".yaml", "1 check and 2 comparison rules", "History keeps its past runs.", "Delete Available pets only — can't be undone")
	if !selected(m, "Keep Available pets only") {
		t.Fatalf("keep is not selected:\n%s", screen(m))
	}
	press(m, "enter")
	if n := caseCount(t, root); n != 1 {
		t.Fatal("keep deleted the saved request")
	}
	press(m, ":")
	moveTo(t, m, "Delete…")
	press(m, "enter", "down", "enter")
	wantScreen(t, m, "✓ Deleted Available pets only")
	if n := caseCount(t, root); n != 0 {
		t.Fatal("delete kept the saved request")
	}
}

func TestDeleteNamesTheScenariosThatUseIt(t *testing.T) {
	var rec recorder
	root, _ := draftWorkspace(t, rec.server(t, 200).URL)
	c := savedUnder(t, root, "GET /pets/{petId}", "Login", nil)
	if _, err := project.SaveScenario(root, project.Scenario{ID: uuid.NewString(), Name: "Checkout", Steps: []project.ScenarioStep{{ID: "one", CaseID: c.ID}}}, "", false); err != nil {
		t.Fatal(err)
	}
	m := newModel(t, root, 140, 40)
	moveTo(t, m, "Login")
	press(m, ":")
	moveTo(t, m, "Delete…")
	press(m, "enter")
	wantScreen(t, m, "Delete Login?", "Checkout", "Keep Login")
	rejectScreen(t, m, "can't be undone")
	press(m, "enter")
	if n := caseCount(t, root); n != 1 {
		t.Fatal("a saved request a scenario uses was deleted")
	}
}

func TestLeavingWithUnsavedEditsAsks(t *testing.T) {
	root := workspace(t, "https://api.example.test", "staging", false)
	c := saveCase(t, root, "Items", project.RequestDraft{Module: "api", Method: "GET", URL: "/items"})
	m := newModel(t, root)
	edit := func(url string) {
		press(m, "enter", "enter", "ctrl+u")
		typeText(m, url)
		press(m, "enter")
		wantScreen(t, m, "edited · Items")
	}
	edit("/edited")
	// S14: leaving asks, with Keep editing selected.
	press(m, "esc")
	wantScreen(t, m, "Items has unsaved edits", "You changed the URL.", "Save changes  cases/"+c.ID[:8], "Discard changes — the edit is lost")
	if !selected(m, "Keep editing") {
		t.Fatalf("keep editing is not selected:\n%s", screen(m))
	}
	press(m, "enter")
	wantScreen(t, m, "edited · Items", "/edited")
	// Save changes writes, then leaves.
	press(m, "esc", "down", "enter")
	wantScreen(t, m, "Endpoints")
	rejectScreen(t, m, "has unsaved edits")
	if current, _ := project.GetCase(root, c.ID); current.Request.URL != "/edited" {
		t.Fatalf("save changes did not write: %+v", current.Request)
	}
	// Discard changes drops the edit, then leaves.
	edit("/discarded")
	press(m, "esc", "down", "down", "enter")
	wantScreen(t, m, "Endpoints")
	if current, _ := project.GetCase(root, c.ID); current.Request.URL != "/edited" {
		t.Fatal("discard wrote the edit")
	}
	press(m, "enter")
	wantScreen(t, m, "saved · Items", "/edited")
	rejectScreen(t, m, "/discarded")
	// Switching place keeps the draft; S13: its row is marked unsaved.
	press(m, "esc")
	edit("/again")
	press(m, "1")
	rejectScreen(t, m, "has unsaved edits")
	if line := lineWith(m, "GET     Items"); !strings.Contains(line, "●") || !strings.Contains(line, "unsaved") {
		t.Fatalf("row lacks the unsaved marker:\n%s", screen(m))
	}
	press(m, "enter")
	wantScreen(t, m, "edited · Items", "/again")
}

func TestQuitWithUnsavedEditsSavesAllOrNamesWhatIsLost(t *testing.T) {
	root := workspace(t, "https://api.example.test", "staging", false)
	a := saveCase(t, root, "Items", project.RequestDraft{Module: "api", Method: "GET", URL: "/items"})
	b := saveCase(t, root, "Orders", project.RequestDraft{Module: "api", Method: "GET", URL: "/orders"})
	newQuitModel := func() *tui.Model {
		m := newModel(t, root)
		for _, name := range []string{"Items", "Orders"} {
			moveTo(t, m, name)
			press(m, "enter", "enter", "ctrl+u")
			typeText(m, "/"+strings.ToLower(name)+"-edited")
			press(m, "enter")
			// Switching place keeps the edit.
			press(m, "1")
		}
		return m
	}
	m := newQuitModel()
	if cmd := send(m, "q"); cmd != nil {
		t.Fatal("quit skipped the unsaved-edits question")
	}
	// S15: what is unsaved is listed, Keep working is selected.
	wantScreen(t, m, "Quit Reqscope?", "Unsaved edits:", "Items", "Orders", "the URL", "Save all and quit", "Discard edits and quit — 2 edits are lost")
	if !selected(m, "Keep working") {
		t.Fatalf("keep working is not selected:\n%s", screen(m))
	}
	send(m, "down")
	if cmd := send(m, "enter"); cmd == nil {
		t.Fatal("save all did not quit")
	}
	for id, want := range map[string]string{a.ID: "/items-edited", b.ID: "/orders-edited"} {
		if c, _ := project.GetCase(root, id); c.Request.URL != want {
			t.Fatalf("save all wrote %q, want %q", c.Request.URL, want)
		}
	}
}
