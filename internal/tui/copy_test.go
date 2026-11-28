package tui_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nikhil-sharma-b/reqscope/internal/project"
	"github.com/nikhil-sharma-b/reqscope/internal/tui"
)

// copyWorkspace imports GET /pets/{id} and opens it with staging selected.
func copyWorkspace(t *testing.T, url string) (string, *tui.Model) {
	t.Helper()
	root := workspace(t, url, "staging", true)
	document := "openapi: 3.0.3\ninfo: {title: Pets, version: '1'}\npaths: {'/pets/{id}': {get: {parameters: [{name: id, in: path, required: true, schema: {type: integer}}], responses: {'200': {description: OK}}}}}\n"
	file := filepath.Join(t.TempDir(), "api.yaml")
	os.WriteFile(file, []byte(document), 0o600)
	spec, err := project.ImportSpecification(root, file, false)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := project.Load(root)
	e, _ := s.Resolve("staging")
	e.BaseURLs[spec.ModuleID] = url
	if err := project.SaveEnvironment(root, e.Environment, e.Revision, false, false); err != nil {
		t.Fatal(err)
	}
	m := newModel(t, root, 120, 36)
	return root, m
}

func TestYCopiesFromAnEndpointThroughADialog(t *testing.T) {
	_, m := copyWorkspace(t, "https://api.example.test/v2")
	press(m, "u", "p")
	rejectScreen(t, m, "Copied")
	press(m, "y")
	wantScreen(t, m, "Copy · GET /pets/{id}", "URL", "https://api.example.test/v2/pets/{id}", "Path", "As curl", "enter copy")
	if !selected(m, "URL") {
		t.Fatal("URL is not selected")
	}
	if got := clipboardOf(m, "enter"); got != "https://api.example.test/v2/pets/{id}" {
		t.Fatalf("clipboard %q", got)
	}
	wantScreen(t, m, "Copied URL")
	rejectScreen(t, m, "Copy · GET")
	press(m, "y", "down", "down")
	if got := clipboardOf(m, "enter"); got != "curl 'https://api.example.test/v2/pets/{id}'" {
		t.Fatalf("curl %q", got)
	}
}

func TestCopyWithoutAnEnvironmentOffersThePathOnly(t *testing.T) {
	root := t.TempDir()
	project.Init(root, "Pets", false)
	document := "openapi: 3.0.3\ninfo: {title: Pets, version: '1'}\npaths: {'/pets/{id}': {get: {responses: {'200': {description: OK}}}}}\n"
	file := filepath.Join(t.TempDir(), "api.yaml")
	os.WriteFile(file, []byte(document), 0o600)
	if _, err := project.ImportSpecification(root, file, false); err != nil {
		t.Fatal(err)
	}
	m := newModel(t, root, 120, 36)
	press(m, "y")
	wantScreen(t, m, "Choose an environment with e to resolve it", "Needs an environment for its URL")
	if !selected(m, "Path") {
		t.Fatalf("Path is not selected:\n%s", screen(m))
	}
	press(m, "up")
	if !selected(m, "Path") {
		t.Fatal("the cursor stopped on a URL that cannot be copied")
	}
	if got := clipboardOf(m, "enter"); got != "/pets/{id}" {
		t.Fatalf("clipboard %q", got)
	}
}

func TestCopyKeepsSecretsAsReferencesAndCopiesTheResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":42}`)
	}))
	defer server.Close()
	root := workspace(t, server.URL, "staging", true)
	saveCase(t, root, "Pet", project.RequestDraft{Module: "api", Method: "POST", URL: "/pets", BodyType: "json", Body: `{"name":"Biscuit"}`,
		Headers: []project.RequestField{{Name: "Authorization", Value: "{{secret:login}}"}}})
	m := newModel(t, root, 120, 36)
	press(m, "y")
	wantScreen(t, m, "Copy · Pet", "Request as JSON")
	press(m, "down", "down")
	curl := clipboardOf(m, "enter")
	for _, want := range []string{"curl -X POST '" + server.URL + "/pets'", "-H 'Authorization: {{secret:login}}'", `--data-raw '{"name":"Biscuit"}'`} {
		if !strings.Contains(curl, want) {
			t.Fatalf("curl lacks %q: %s", want, curl)
		}
	}
}

func TestCopyFromTheResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":42}`)
	}))
	defer server.Close()
	root := workspace(t, server.URL, "staging", true)
	saveCase(t, root, "Pet", project.RequestDraft{Module: "api", Method: "GET", URL: "/pets/42"})
	m := newModel(t, root, 120, 36)
	press(m, "enter", "s")
	wantScreen(t, m, "200 OK")
	press(m, "y")
	wantScreen(t, m, "Copy · Response", "Body", "Headers", "Status line")
	if got := clipboardOf(m, "enter"); got != `{"id":42}` {
		t.Fatalf("body %q", got)
	}
	press(m, "y", "down")
	if got := clipboardOf(m, "enter"); !strings.Contains(got, "content-type: application/json") {
		t.Fatalf("headers %q", got)
	}
}

func TestCopyFromAHistoryRun(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "kept body") }))
	defer server.Close()
	root := workspace(t, server.URL, "staging", false)
	if _, err := project.Send(t.Context(), root, "staging", project.RequestDraft{Module: "api", Method: "GET", URL: "/pets"}, project.SendOptions{Interactive: true}); err != nil {
		t.Fatal(err)
	}
	m := newModel(t, root, 120, 36)
	press(m, "2", "y")
	wantScreen(t, m, "Response body", "Request URL", "As curl")
	if got := clipboardOf(m, "enter"); got != "kept body" {
		t.Fatalf("body %q", got)
	}
}
