package tui_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
	"github.com/nikhil-sharma-b/reqscope/internal/tui"
)

const petstore = `openapi: 3.0.3
info: {title: Petstore, version: '1'}
paths:
  /pets:
    get: {summary: List pets, description: Returns pets the store holds., tags: [pets], parameters: [{name: limit, in: query, schema: {type: integer, default: 20}}], responses: {'200': {description: Pet list}}}
    post: {summary: Add a pet, tags: [pets], responses: {'201': {description: Created}}}
  /pets/{petId}:
    delete: {summary: Delete a pet, tags: [pets], parameters: [{name: petId, in: path, required: true, schema: {type: integer}}], responses: {'204': {description: Deleted}}}
  /store/orders:
    post: {summary: Place an order, tags: [store], responses: {'200': {description: OK}}}
  /store/orders/{orderId}:
    delete: {summary: Cancel an order, tags: [store], responses: {'204': {description: Cancelled}}}
  /health:
    get: {summary: Health check, responses: {'200': {description: OK}}}
`

// browseWorkspace imports the petstore with an environment that reaches
// server, and returns the endpoint IDs by "METHOD path".
func browseWorkspace(t *testing.T, server string) (string, map[string]string) {
	t.Helper()
	root := workspace(t, server, "staging", false)
	file := filepath.Join(t.TempDir(), "petstore.yaml")
	os.WriteFile(file, []byte(petstore), 0600)
	spec, err := project.ImportSpecification(root, file, false)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := project.Load(root)
	e, _ := s.Resolve("staging")
	e.BaseURLs[spec.ModuleID] = server
	if err := project.SaveEnvironment(root, e.Environment, e.Revision, false, false); err != nil {
		t.Fatal(err)
	}
	review, _ := project.ReviewAccess(root, "staging")
	if err := project.ApproveAccess(root, review); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, ep := range spec.Endpoints {
		ids[ep.Method+" "+ep.Path] = ep.ID
	}
	return root, ids
}

func linkedCase(t *testing.T, root, name, endpoint string, status int) project.CaseResource {
	t.Helper()
	c := project.Case{ID: uuid.NewString(), Name: name, Request: project.RequestDraft{EndpointID: endpoint, Query: []project.RequestField{{Name: "status", Value: "available"}}}}
	if status != 0 {
		c.Validation = map[string]any{"assertions": []any{map[string]any{"kind": "status-equals", "value": status}}}
	}
	saved, err := project.SaveCase(root, c, "", false)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// rowAfter is the screen row below the one holding text.
func rowAfter(m *tui.Model, text string) string {
	lines := strings.Split(screen(m), "\n")
	for i, line := range lines[:len(lines)-1] {
		if strings.Contains(line, text) {
			return lines[i+1]
		}
	}
	return ""
}

func TestSavedRequestsSitUnderTheirEndpointWithTheirLastResult(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("[]")) }))
	defer server.Close()
	root, ids := browseWorkspace(t, server.URL)
	passing := linkedCase(t, root, "Available pets only", ids["GET /pets"], 200)
	failing := linkedCase(t, root, "Newest 5", ids["GET /pets"], 201)
	linkedCase(t, root, "Order with two pets", ids["POST /store/orders"], 0)
	for _, c := range []project.CaseResource{passing, failing} {
		project.SendCase(context.Background(), root, "staging", c.ID, nil, project.SendOptions{})
	}
	m := newModel(t, root, 120, 36)
	// E1: grouped by tag, untagged last; the count is endpoints, not rows.
	wantScreen(t, m, "Endpoints 6", "pets", "store", "(no tag)", "Health check")
	if !strings.Contains(rowAfter(m, "GET     /pets "), "Available pets only") || !strings.Contains(rowAfter(m, "Available pets only"), "Newest 5") {
		t.Fatalf("saved requests are not under their endpoint:\n%s", screen(m))
	}
	// S1: each row carries its last result.
	for name, result := range map[string]string{"Available pets only": "✓ just now", "Newest 5": "✕ 1 check", "Order with two pets": "not run"} {
		if !selectedOrRow(m, name, result) {
			t.Fatalf("%s lacks %q:\n%s", name, result, screen(m))
		}
	}
	// An endpoint with none shows nothing extra.
	if row := rowAfter(m, "Add a pet"); !strings.Contains(row, "DELETE") {
		t.Fatalf("an endpoint without saved requests grew a row: %q", row)
	}
	// S2: selecting one previews its summary.
	press(m, "j")
	if !selected(m, "Available pets only") {
		t.Fatalf("j did not reach the saved request:\n%s", screen(m))
	}
	wantScreen(t, m, "GET /pets?status=available", "cases/"+passing.ID+".yaml", "Checks", "status", "= 200", "Last run", "✓ passed", "enter open request", "s run", ": actions")
	press(m, "j")
	wantScreen(t, m, "✕ 1 check failed")
	press(m, "enter")
	wantScreen(t, m, "saved under GET /pets", "Newest 5")
}

// selectedOrRow reports whether one screen row holds both texts.
func selectedOrRow(m *tui.Model, a, b string) bool {
	for _, line := range strings.Split(screen(m), "\n") {
		if strings.Contains(line, a) && strings.Contains(line, b) {
			return true
		}
	}
	return false
}

func TestRunningASavedRowSendsItAsSavedAndUpdatesItsResult(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++ }))
	defer server.Close()
	root, ids := browseWorkspace(t, server.URL)
	linkedCase(t, root, "Available pets only", ids["GET /pets"], 200)
	m := newModel(t, root, 120, 36)
	if !selectedOrRow(m, "Available pets only", "not run") {
		t.Fatalf("not run missing:\n%s", screen(m))
	}
	press(m, "j", "s")
	if calls != 1 {
		t.Fatalf("calls=%d", calls)
	}
	// The response has focus after a send: esc steps back through the request.
	press(m, "esc", "esc")
	if !selectedOrRow(m, "Available pets only", "✓ just now") {
		t.Fatalf("the row did not take the new result:\n%s", screen(m))
	}
}

func TestFindCountsMatchesFiltersByVerbAndRecovers(t *testing.T) {
	root, ids := browseWorkspace(t, "http://127.0.0.1:1")
	linkedCase(t, root, "Available pets only", ids["GET /pets"], 0)
	linkedCase(t, root, "Newest 5", ids["GET /pets"], 0)
	m := newModel(t, root, 120, 36)
	// E3: the match count is in the pane title; saved rows follow the find.
	press(m, "/")
	typeText(m, "pets")
	wantScreen(t, m, "/ pets", "Endpoints 3 of 6", "Available pets only")
	rejectScreen(t, m, "Newest 5", "Health check")
	press(m, "enter")
	// A saved request's name finds it under its endpoint.
	press(m, "esc", "/")
	typeText(m, "newest")
	wantScreen(t, m, "Endpoints 1 of 6", "List pets", "Newest 5")
	rejectScreen(t, m, "Available pets only")
	press(m, "esc", "/")
	typeText(m, "pets")
	press(m, "enter")
	wantScreen(t, m, "Endpoints 3 of 6")
	press(m, "esc")
	wantScreen(t, m, "Endpoints 6", "Newest 5")
	// E4: typing a verb finds by method.
	// One key at a time: a burst reading "delete" is the Delete key.
	press(m, "/", "d", "e", "l", "e", "t", "e")
	wantScreen(t, m, "Endpoints 2 of 6", "/pets/{petId}", "/store/orders/{orderId}")
	rejectScreen(t, m, "List pets", "Place an order")
	press(m, "esc")
	// E5: no matches shows one recovery line, and esc clears.
	press(m, "/")
	typeText(m, "invoices")
	press(m, "enter")
	wantScreen(t, m, "Endpoints 0 of 6", "No endpoints match “invoices”.", "esc clears the find and shows all 6.", "Nothing selected.", "esc clear find")
	press(m, "esc")
	wantScreen(t, m, "Endpoints 6", "List pets")
}

func TestEndpointsFromSeveralSourcesMarkDeprecatedAndPartlySupported(t *testing.T) {
	root := workspace(t, "http://127.0.0.1:1", "staging", false)
	long := "/stores/{storeId}/inventory/items/{itemId}/history/adjustments/{adjustmentId}/notes"
	// Imported in a fixed order, so the list order the test walks is too.
	for _, source := range []struct{ name, body string }{
		{"pets.yaml", "openapi: 3.0.3\ninfo: {title: Pets, version: '1'}\npaths:\n  /pets: {get: {summary: List pets, responses: {'200': {description: OK}}}}\n  /pets/legacy: {get: {summary: Old export, deprecated: true, responses: {'200': {description: OK}}}}\n"},
		{"billing.yaml", "openapi: 3.0.3\ninfo: {title: Billing, version: '1'}\npaths:\n  /invoices: {get: {summary: List invoices, responses: {'200': {description: OK, content: {application/json: {schema: {oneOf: [{type: string}, {type: integer}]}}}}}}}\n  " + long + ": {get: {summary: Item notes, responses: {'200': {description: OK}}}}\n"},
	} {
		file := filepath.Join(t.TempDir(), source.name)
		os.WriteFile(file, []byte(source.body), 0600)
		if _, err := project.ImportSpecification(root, file, false); err != nil {
			t.Fatal(err)
		}
	}
	m := newModel(t, root, 80, 24)
	// E7: each source is a heading naming the API and where it came from.
	wantScreen(t, m, "Pets  ", "pets.yaml", "Billing  ", "billing.yaml")
	// E8: deprecated stays selectable; diagnostics are marked; long paths
	// are cut with an ellipsis.
	wantScreen(t, m, "deprecated · Old export", "▲ List invoices", "…")
	rejectScreen(t, m, long)
	moveTo(t, m, "Old export")
	moveTo(t, m, "List invoices")
	press(m, "tab")
	wantScreen(t, m, "GET /invoices", "tab › Endpoints", "Partly supported", "You can still open and send it.", "tab back to list", "↑↓ scroll")
	press(m, "tab")
	wantScreen(t, m, "Endpoints 4  tab › Preview")
}

func TestSavedRequestsAreNoLongerAPlace(t *testing.T) {
	root, _ := browseWorkspace(t, "http://127.0.0.1:1")
	m := newModel(t, root)
	press(m, ":")
	typeText(m, "go to saved")
	wantScreen(t, m, "No commands match")
	press(m, "esc", "esc")
	if _, err := tui.Bindings(tui.KeyConfig{Bindings: map[string][]string{"saved": {"4"}, "method-filter": {"m"}, "group-by-tag": {"t"}}}); err != nil {
		t.Fatalf("a keys.yaml naming retired actions no longer loads: %v", err)
	}
}
