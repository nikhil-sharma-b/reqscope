package tui_test

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nikhil-sharma-b/reqscope/internal/project"
	"github.com/nikhil-sharma-b/reqscope/internal/tui"
)

const responsePetstore = `openapi: 3.0.3
info: {title: Petstore, version: '1'}
paths:
  /pets:
    get:
      summary: List pets
      parameters:
        - {name: limit, in: query, schema: {type: integer}}
      responses:
        '200': {description: OK, content: {application/json: {schema: {type: array, items: {$ref: '#/components/schemas/ListedPet'}}}}}
  /pets/{petId}:
    get:
      summary: Find pet by ID
      parameters:
        - {name: petId, in: path, required: true, schema: {type: integer}}
      responses:
        '200': {description: OK, content: {application/json: {schema: {$ref: '#/components/schemas/Pet'}}}}
        '404': {description: Pet not found, content: {application/json: {schema: {$ref: '#/components/schemas/Error'}}}}
        '5XX': {description: Server error, content: {application/json: {schema: {$ref: '#/components/schemas/Error'}}}}
    delete:
      summary: Delete a pet
      parameters:
        - {name: petId, in: path, required: true, schema: {type: integer}}
      responses:
        '204': {description: Deleted}
  /pets/{petId}/photo:
    get:
      summary: Pet photo
      parameters:
        - {name: petId, in: path, required: true, schema: {type: integer}}
      responses:
        '200': {description: Photo, content: {image/png: {schema: {type: string, format: binary}}}}
components:
  schemas:
    Pet:
      type: object
      required: [id, name]
      properties:
        id: {type: integer}
        name: {type: string, maxLength: 40}
        tag: {type: string}
    ListedPet:
      type: object
      required: [id, name]
      properties:
        id: {type: integer}
        name: {type: string, pattern: '^(?!admin).+$'}
        tag: {type: string}
        owner: {oneOf: [{type: string}, {type: integer}]}
    Error:
      type: object
      properties:
        code: {type: integer}
        message: {type: string}
`

// petServer answers each kind of response the pane has to describe.
func petServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/v2")
		jsonBody := func(status int, body string) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("ETag", `"a1b2c3"`)
			w.WriteHeader(status)
			io.WriteString(w, body)
		}
		switch {
		case r.Method == "DELETE":
			w.WriteHeader(http.StatusNoContent)
		case path == "/pets":
			var b strings.Builder
			b.WriteString("[")
			for i := range 6000 {
				if i > 0 {
					b.WriteString(",")
				}
				fmt.Fprintf(&b, `{"id":%d,"name":"Pet number %d","tag":"dog"}`, i+1, i+1)
			}
			b.WriteString("]")
			jsonBody(200, b.String())
		case path == "/pets/42/photo":
			w.Header().Set("Content-Type", "image/png")
			w.Write(append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 2048)...))
		case path == "/pets/301":
			http.Redirect(w, r, "https://api.petstore.test/v2/pets/42", http.StatusMovedPermanently)
		case path == "/pets/9999":
			jsonBody(404, `{"code":404,"message":"Pet not found"}`)
		case path == "/pets/500":
			jsonBody(500, `{"code":"E_DB","message":"database unavailable"}`)
		default:
			jsonBody(200, `{"id":42,"name":"Biscuit","tag":"dog"}`)
		}
	}))
}

// responseWorkspace imports the response petstore with staging at base/v2.
func responseWorkspace(t *testing.T, base string) (string, map[string]string) {
	t.Helper()
	root := workspace(t, base+"/v2", "staging", true)
	file := filepath.Join(t.TempDir(), "petstore.yaml")
	os.WriteFile(file, []byte(responsePetstore), 0600)
	spec, err := project.ImportSpecification(root, file, false)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := project.Load(root)
	e, _ := s.Resolve("staging")
	e.BaseURLs[spec.ModuleID] = base + "/v2"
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

var probes int

// sendSaved saves the request under a new name, opens it and sends it.
func sendSaved(t *testing.T, root string, d project.RequestDraft, size ...int) *tui.Model {
	t.Helper()
	probes++
	name := fmt.Sprintf("Probe %03d", probes)
	saveCase(t, root, name, d)
	if len(size) == 0 {
		size = []int{140, 40}
	}
	m := newModel(t, root, size...)
	moveTo(t, m, name)
	press(m, "enter")
	press(m, "s")
	return m
}

func petDraft(ids map[string]string, method, path, petID string) project.RequestDraft {
	d := project.RequestDraft{EndpointID: ids[method+" "+path]}
	if petID != "" {
		d.Path = map[string]string{"petId": petID}
	}
	return d
}

func TestResponseKindsSayWhatHappened(t *testing.T) {
	server := petServer()
	defer server.Close()
	root, ids := responseWorkspace(t, server.URL)

	t.Run("R9 contract checks pass", func(t *testing.T) {
		m := sendSaved(t, root, petDraft(ids, "GET", "/pets/{petId}", "42"))
		wantScreen(t, m, "✓ 200 OK", "ms · ", "application/json", `"name": "Biscuit"`, "Contract", "✓ all 3 checks pass", "— status, content type, body Pet")
		rejectScreen(t, m, "not validated")
		wantScreen(t, m, "enter headers", "tab request", "esc back", "✓ 200 in")
	})
	t.Run("R10 204 no content", func(t *testing.T) {
		m := sendSaved(t, root, petDraft(ids, "DELETE", "/pets/{petId}", "42"))
		wantScreen(t, m, "✓ 204 No Content", "empty body", "No body, as the contract expects for 204.", "✓ all 2 checks pass", "— status 204, no body")
	})
	t.Run("R11 redirect reported, not followed", func(t *testing.T) {
		m := sendSaved(t, root, petDraft(ids, "GET", "/pets/{petId}", "301"))
		wantScreen(t, m, "→ 301 Moved Permanently", "not followed", "Location", "https://api.petstore.test/v2/pets/42",
			"Reqscope never follows redirects", "Next step", "If the move is permanent, update", "✕ 301 is not in the contract", "— for this operation", "▲ 301 not followed")
	})
	t.Run("R12 documented 4xx", func(t *testing.T) {
		m := sendSaved(t, root, petDraft(ids, "GET", "/pets/{petId}", "9999"))
		wantScreen(t, m, "✕ 404 Not Found", `"message": "Pet not found"`, "✓ all 3 checks pass", "— 404 is documented: Pet not found", "▲ 404 in")
	})
	t.Run("R13 5xx with a contract mismatch", func(t *testing.T) {
		m := sendSaved(t, root, petDraft(ids, "GET", "/pets/{petId}", "500"))
		wantScreen(t, m, "✕ 500 Internal Server Error", "✕ 1 mismatch", "— 2 of 3 checks pass", "field", "body.code", "expected", "integer (Error.code)", "actual", `string "E_DB"`, "✕ 500 · 1 contract mismatch")
	})
	t.Run("R14 large body truncated and partly checked", func(t *testing.T) {
		m := sendSaved(t, root, petDraft(ids, "GET", "/pets", ""))
		wantScreen(t, m, "Response · 1–", "lines", "Showing the first 256 kB of", "▲ partly checked", "— 3 checks pass, 2 rules not validated", "not validated",
			"ListedPet.name pattern", "lookahead unsupported", "ListedPet.owner oneOf", "unsupported", "· body truncated")
	})
	t.Run("R15 binary body described", func(t *testing.T) {
		d := petDraft(ids, "GET", "/pets/{petId}/photo", "42")
		m := sendSaved(t, root, d)
		wantScreen(t, m, "✓ 200 OK", "image/png", "Binary body, not shown.", "✓ all 2 checks pass", "— status, content type")
	})
	t.Run("R16 headers view", func(t *testing.T) {
		m := sendSaved(t, root, petDraft(ids, "GET", "/pets/{petId}", "42"))
		press(m, "enter")
		wantScreen(t, m, "Response · headers", "content-type", "application/json", "etag", `"a1b2c3"`, "Enter shows the body again.", "enter body")
		press(m, "enter")
		wantScreen(t, m, "Contract")
		rejectScreen(t, m, "Response · headers")
	})
}

func TestNetworkFailuresSayWhyAndWhatToDoNext(t *testing.T) {
	nothing := "Nothing reached the contract checks."
	t.Run("R17 timeout", func(t *testing.T) {
		slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		}))
		defer slow.Close()
		root, ids := responseWorkspace(t, slow.URL)
		d := petDraft(ids, "GET", "/pets/{petId}", "42")
		d.TimeoutMS = 100
		m := sendSaved(t, root, d)
		wantScreen(t, m, "Response · no response", "– no response", "Timed out after 100 ms", "sent nothing back", "Next step", "raise timeoutMs", nothing, "s send again", "tab request", "✕ Timed out")
	})
	t.Run("R18 DNS", func(t *testing.T) {
		root, ids := responseWorkspace(t, "http://reqscope-missing.invalid")
		m := sendSaved(t, root, petDraft(ids, "GET", "/pets/{petId}", "42"))
		wantScreen(t, m, "Response · no response", "Could not find reqscope-missing.invalid", "does not resolve on this network (DNS).", "Next step", "Check the staging URL for typos", nothing, "✕ DNS lookup failed")
	})
	t.Run("R19 connection refused", func(t *testing.T) {
		l, _ := net.Listen("tcp", "127.0.0.1:0")
		addr := l.Addr().String()
		l.Close()
		root, ids := responseWorkspace(t, "http://"+addr)
		m := sendSaved(t, root, petDraft(ids, "GET", "/pets/{petId}", "42"))
		wantScreen(t, m, "Response · no response", "Connection refused", "Nothing is listening at "+addr+".", "Next step", "Check the service is running", nothing, "✕ Connection refused")
	})
	t.Run("R20 TLS error", func(t *testing.T) {
		secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		defer secure.Close()
		root, ids := responseWorkspace(t, secure.URL)
		m := sendSaved(t, root, petDraft(ids, "GET", "/pets/{petId}", "42"))
		wantScreen(t, m, "Response · no response", "TLS certificate not trusted", "is self-signed.", "Next step", "Add your company CA", nothing, "✕ TLS error")
	})
}

func TestResponseAt80x24MatchesN4(t *testing.T) {
	server := petServer()
	defer server.Close()
	root, ids := responseWorkspace(t, server.URL)
	m := sendSaved(t, root, petDraft(ids, "GET", "/pets/{petId}", "42"), 80, 24)
	lines := strings.Split(screen(m), "\n")
	if len(lines) != 24 {
		t.Fatalf("%d rows", len(lines))
	}
	for i, line := range lines {
		if w := ansiWidth(line); w > 80 {
			t.Fatalf("row %d is %d wide", i, w)
		}
	}
	// N4: the response pane alone, focused, with the request named.
	if !strings.Contains(lines[5], "Response  tab › Request") {
		t.Fatalf("pane title:\n%s", screen(m))
	}
	wantScreen(t, m, "✓ 200 OK", `"id": 42`, "Contract", "✓ all 3 checks pass", "enter headers", "tab request", "✓ 200 in")
}
