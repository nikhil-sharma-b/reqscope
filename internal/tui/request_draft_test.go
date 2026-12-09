package tui_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/nikhil-sharma-b/reqscope/internal/project"
	"github.com/nikhil-sharma-b/reqscope/internal/tui"
)

const draftPetstore = `openapi: 3.0.3
info: {title: Petstore, version: '1'}
paths:
  /pets/{petId}:
    get:
      summary: Find pet by ID
      parameters:
        - {name: petId, in: path, required: true, schema: {type: integer, minimum: 1}}
        - {name: include, in: query, schema: {type: string, enum: [owner, photos]}}
        - {name: X-Request-Id, in: header, schema: {type: string, format: uuid}}
        - {name: Accept-Language, in: header, schema: {type: string, default: en}}
      responses: {'200': {description: OK, content: {application/json: {schema: {$ref: '#/components/schemas/Pet'}}}}}
  /pets:
    post:
      summary: Add a pet
      requestBody: {required: true, content: {application/json: {schema: {$ref: '#/components/schemas/Pet'}, example: {name: Rex, status: available}}}}
      responses: {'201': {description: Created}}
components:
  schemas:
    Pet: {type: object, properties: {id: {type: integer}, name: {type: string}, status: {type: string}}}
`

// draftWorkspace imports the petstore with staging pointing at server/v2 and
// returns the endpoint IDs by "METHOD path".
func draftWorkspace(t *testing.T, server string) (string, map[string]string) {
	t.Helper()
	root := workspace(t, server+"/v2", "staging", true)
	file := filepath.Join(t.TempDir(), "petstore.yaml")
	os.WriteFile(file, []byte(draftPetstore), 0600)
	spec, err := project.ImportSpecification(root, file, false)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := project.Load(root)
	e, _ := s.Resolve("staging")
	e.BaseURLs[spec.ModuleID] = server + "/v2"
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

// openGetPet opens the GET /pets/{petId} draft from Endpoints.
func openGetPet(t *testing.T, m *tui.Model) {
	t.Helper()
	moveTo(t, m, "/pets/{petId}")
	press(m, "enter")
	wantScreen(t, m, "from the contract for GET /pets/{petId}")
}

func lineWith(m *tui.Model, text string) string {
	for _, line := range strings.Split(screen(m), "\n") {
		if strings.Contains(line, text) {
			return line
		}
	}
	return ""
}

func TestDraftShowsWhereItGoesAndWhatIsMissing(t *testing.T) {
	root, _ := draftWorkspace(t, "https://staging.petstore.test")
	m := newModel(t, root, 120, 36)
	openGetPet(t, m)
	// R1: one resolved URL, the draft state, and the source underneath.
	request := lineWith(m, "GET     https://staging.petstore.test/v2/pets/{petId}")
	if request == "" || !strings.HasSuffix(strings.TrimSpace(request), "unsaved") {
		t.Fatalf("request line:\n%s", screen(m))
	}
	rejectScreen(t, m, "‹ Endpoints")
	// Required empty fields say so, with their type; the hint bar counts them.
	wantScreen(t, m, "Path", "required · integer", "Fill petId to send.", "1 required field is empty")
	// Contract defaults are faint until edited; optional inputs wait below.
	wantScreen(t, m, "Accept-Language  en (default)", "Optional, not sent", "owner  (allowed)", "uuid  (format)", "Enter on an optional row adds it.")
	// FieldRow: values start after a 16-cell label column.
	if line := lineWith(m, "Accept-Language"); !strings.Contains(line, "Accept-Language  en") {
		t.Fatalf("label column: %q", line)
	}
	wantScreen(t, m, "s send", "enter edit field", "tab response", "esc back")
}

func TestDraftMasksSecretsAndWarnsAboutUnsetVariables(t *testing.T) {
	root, ids := draftWorkspace(t, "https://staging.petstore.test")
	saveCase(t, root, "Pet 42", project.RequestDraft{EndpointID: ids["GET /pets/{petId}"], Path: map[string]string{"petId": "42"},
		Query:   []project.RequestField{{Name: "region", Value: "{{region}}"}},
		Headers: []project.RequestField{{Name: "Authorization", Value: "Bearer {{secret:token}}"}}})
	m := newModel(t, root, 120, 36)
	moveTo(t, m, "Pet 42")
	press(m, "enter")
	wantScreen(t, m, "saved · Pet 42", "saved under GET /pets/{petId}", "https://staging.petstore.test/v2/pets/42?region={{region}}")
	wantScreen(t, m, "Bearer ••••••••  {{secret:token}}", "{{region}} is not set in staging")
}

func TestDraftEditsAFieldInlineAndAddsOptionalRows(t *testing.T) {
	root, _ := draftWorkspace(t, "https://staging.petstore.test")
	m := newModel(t, root, 120, 36)
	openGetPet(t, m)
	moveTo(t, m, "required · integer")
	// R3: enter edits inline; esc drops the edit.
	press(m, "enter")
	typeText(m, "7")
	wantScreen(t, m, "Integer, min 1. enter keeps it, esc discards it.", "enter keep value", "esc discard edit")
	press(m, "esc")
	wantScreen(t, m, "required · integer")
	// Enter keeps it, and the request line follows.
	press(m, "enter")
	typeText(m, "42")
	press(m, "enter")
	wantScreen(t, m, "https://staging.petstore.test/v2/pets/42")
	rejectScreen(t, m, "required field")
	// R4: enter on an optional row adds it, query and header in their own syntax.
	moveTo(t, m, "owner  (allowed)")
	press(m, "enter")
	wantScreen(t, m, "include added to the query", "Query  ?name=value in the URL", "https://staging.petstore.test/v2/pets/42?include=owner")
	moveTo(t, m, "uuid  (format)")
	press(m, "enter")
	wantScreen(t, m, "X-Request-Id added to the headers", "Headers  Name: value", "none left")
	// Editing a default makes it a real header.
	press(m, "g")
	moveTo(t, m, "en (default)")
	press(m, "enter", "ctrl+u")
	typeText(m, "fr")
	press(m, "enter")
	rejectScreen(t, m, "(default)")
	wantScreen(t, m, "Accept-Language  fr")
}

func TestDraftAddsQueryParametersAndHeadersFromTheirSections(t *testing.T) {
	type sent struct {
		query url.Values
		trace string
	}
	got := make(chan sent, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- sent{r.URL.Query(), r.Header.Get("X-Trace")}
	}))
	defer server.Close()
	root, _ := draftWorkspace(t, server.URL)
	m := newModel(t, root, 120, 36)
	openGetPet(t, m)
	moveTo(t, m, "required · integer")
	press(m, "enter")
	typeText(m, "42")
	press(m, "enter")
	// Query and Headers are there before they have rows, each ending in an
	// add row that enter opens.
	wantScreen(t, m, "Query  ?name=value in the URL", "Headers  Name: value")
	moveTo(t, m, "+ add")
	wantScreen(t, m, "Enter adds a query parameter. Paste a=1&b=2", "several at once.")
	press(m, "enter")
	typeText(m, "limit=5")
	press(m, "enter")
	wantScreen(t, m, "/v2/pets/42?limit=5")
	// The add row stays selected for the next one; a pasted query string
	// adds each of its parameters, decoded.
	if !selected(m, "+ add") {
		t.Fatalf("add row not selected after adding:\n%s", screen(m))
	}
	press(m, "enter")
	typeText(m, "?sort=name&q=two%20words")
	press(m, "enter")
	wantScreen(t, m, "2 query parameters added", "/v2/pets/42?limit=5&q=two+words&sort=name")
	if line := lineWith(m, "two words"); !strings.Contains(line, "q ") {
		t.Fatalf("decoded row: %q", line)
	}
	// The headers' add row works the same way.
	press(m, "j")
	moveTo(t, m, "+ add")
	wantScreen(t, m, "Enter adds a header.")
	press(m, "enter")
	typeText(m, "X-Trace: abc")
	press(m, "enter")
	if line := lineWith(m, "X-Trace"); !strings.Contains(line, "abc") {
		t.Fatalf("header row: %q", line)
	}
	press(m, "s")
	r := <-got
	if r.query.Get("limit") != "5" || r.query.Get("sort") != "name" || r.query.Get("q") != "two words" || r.trace != "abc" {
		t.Fatalf("sent %+v", r)
	}
}

func TestBodyGoesToTheEditorWithAWaitingStateAndComesBackAsADiff(t *testing.T) {
	root, _ := draftWorkspace(t, "https://staging.petstore.test")
	m := newModel(t, root, 120, 36)
	moveTo(t, m, "POST")
	press(m, "enter")
	wantScreen(t, m, "Body  application/json · Pet")
	// The first edit starts from the example; a GUI editor leaves the app live.
	editorScript(t, `exit 0`)
	runEditor(t, m, send(m, "b"))
	wantScreen(t, m, "Body set from the contract example")
	// A first edit of the example comes back as a diff against it.
	editorScript(t, `printf '%s\n' '{' '  "name": "Rex",' '  "status": "sold"' '}' > "$1"`)
	moveTo(t, m, "body")
	runEditor(t, m, send(m, "enter"))
	wantScreen(t, m, "Body updated · 1 line changed", "+   \"status\": \"sold\"")
	editorScript(t, `printf '%s\n' '{' '  "name": "Rex",' '  "status": "available"' '}' > "$1"`)
	runEditor(t, m, send(m, "enter"))
	release := filepath.Join(t.TempDir(), "release")
	script := filepath.Join(t.TempDir(), "editor.sh")
	os.WriteFile(script, []byte("#!/bin/sh\nfor f; do file=$f; done\nwhile [ ! -e "+release+" ]; do sleep 0.01; done\nprintf '%s\\n' '{' '  \"name\": \"Biscuit\",' '  \"tag\": \"dog\",' '  \"status\": \"available\"' '}' > \"$file\"\n"), 0700)
	t.Setenv("VISUAL", "sh "+script+" --wait")
	moveTo(t, m, "body")
	wait := send(m, "enter")
	if wait == nil {
		t.Fatal("no editor started")
	}
	wantScreen(t, m, "Waiting for your editor.", "Esc stops waiting and keeps the old body.", "esc stop waiting", "Editing body in $EDITOR", "open in sh")
	done := make(chan any, 1)
	go func() { done <- wait() }()
	os.WriteFile(release, nil, 0600)
	m.Update(<-done)
	wantScreen(t, m, "Body updated · 1 line changed, 1 added", "changed", "-   \"name\": \"Rex\",", "+   \"name\": \"Biscuit\",", "+   \"tag\": \"dog\",", "Enter opens the editor again.")
	// Esc stops waiting and keeps the body.
	os.Remove(release)
	if wait = send(m, "enter"); wait == nil {
		t.Fatal("no editor started")
	}
	press(m, "esc")
	wantScreen(t, m, "Stopped waiting; the body is unchanged")
	rejectScreen(t, m, "Waiting for your editor.")
	os.WriteFile(release, nil, 0600)
	m.Update(wait())
	wantScreen(t, m, "Biscuit")
	rejectScreen(t, m, "Body updated")
}

func TestSendShowsProgressCancelsAndShowsTheResponse(t *testing.T) {
	slow := make(chan struct{})
	started := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("include") == "photos" {
			started <- struct{}{}
			select {
			case <-slow:
			case <-r.Context().Done():
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":42,"name":"Biscuit"}`)
	}))
	defer server.Close()
	defer close(slow)
	root, ids := draftWorkspace(t, server.URL)
	saveCase(t, root, "Slow pet", project.RequestDraft{EndpointID: ids["GET /pets/{petId}"], Path: map[string]string{"petId": "42"}, Query: []project.RequestField{{Name: "include", Value: "photos"}}})
	m := newModel(t, root, 120, 36)
	openGetPet(t, m)
	moveTo(t, m, "required · integer")
	press(m, "enter")
	typeText(m, "42")
	press(m, "enter")
	wantScreen(t, m, "Press s to send to staging.")
	// R9: the response lands in the response pane, which takes focus.
	press(m, "s")
	wantScreen(t, m, "✓ 200 OK", "application/json", "\"name\": \"Biscuit\"", "Response  tab › Request", "enter headers", "tab request", "esc back", "200 in")
	press(m, "tab")
	wantScreen(t, m, "Request  tab › Response")
	// R7: progress and elapsed time in the hint bar; esc cancels.
	press(m, "esc", "esc")
	moveTo(t, m, "Slow pet")
	press(m, "enter")
	prepare := send(m, "s")
	if prepare == nil {
		t.Fatalf("not sent:\n%s", screen(m))
	}
	_, transport := m.Update(prepare())
	if transport == nil {
		t.Fatalf("not sent:\n%s", screen(m))
	}
	done := make(chan any, 1)
	go func() { done <- transport() }()
	<-started
	wantScreen(t, m, "Response · sending", "Sending GET /pets/42 to staging…", "Esc cancels. Nothing is retried.", "esc cancel")
	if !regexp.MustCompile(`Sending… \d+\.\d s`).MatchString(screen(m)) {
		t.Fatalf("no elapsed time:\n%s", screen(m))
	}
	press(m, "esc")
	m.Update(<-done)
	// R8: the cancelled state says what is known.
	wantScreen(t, m, "Response · cancelled", "No response was received.", "The server may still have handled it.", "Press s to send again.", "s send again", "▲ Cancelled")
}

func TestRequestAt80x24MatchesTheNarrowLayout(t *testing.T) {
	root, _ := draftWorkspace(t, "https://staging.petstore.test")
	m := newModel(t, root, 80, 24)
	openGetPet(t, m)
	lines := strings.Split(screen(m), "\n")
	if len(lines) != 24 {
		t.Fatalf("%d rows", len(lines))
	}
	for i, line := range lines {
		if w := ansiWidth(line); w > 80 {
			t.Fatalf("row %d is %d wide", i, w)
		}
	}
	// N3: request line on rows 3–4, the request pane alone with the response named.
	if !strings.HasPrefix(lines[2], " GET     https://staging.petstore.test/v2/pets/{petId}") || !strings.Contains(lines[3], "from the contract for GET /pets/{petId}") {
		t.Fatalf("request line:\n%s", screen(m))
	}
	if !strings.Contains(lines[5], "Request  tab › Response") {
		t.Fatalf("pane title:\n%s", screen(m))
	}
	// A message wins over hints, which drop from the right.
	wantScreen(t, m, "Path", "Optional, not sent", "s send", "1 required field is empty")
	moveTo(t, m, "required · integer")
	press(m, "enter")
	typeText(m, "42")
	press(m, "enter")
	wantScreen(t, m, "GET     https://staging.petstore.test/v2/pets/42", "s send", "enter edit field", "tab response", "esc back")
}
