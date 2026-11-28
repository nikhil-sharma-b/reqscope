package tui_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
	"github.com/nikhil-sharma-b/reqscope/internal/tui"
)

func startImport(t *testing.T, m *tui.Model, location string) {
	t.Helper()
	press(m, "1", "i")
	typeText(m, location)
	press(m, "enter")
}

func TestImportPreviewAndInspection(t *testing.T) {
	for _, version := range []string{"2.0", "3.0.3", "3.1.0"} {
		for _, format := range []string{"json", "yaml"} {
			t.Run(version+format, func(t *testing.T) {
				root := t.TempDir()
				project.Init(root, "Pets", false)
				m := newModel(t, root, 150, 45)
				field, schema := "openapi", "components: {schemas: {Pet: {type: string, x-team: pets}}}"
				if version == "2.0" {
					field, schema = "swagger", "definitions: {Pet: {type: string, x-team: pets}}"
				}
				document := field + ": '" + version + "'\ninfo: {title: Pets, version: '1'}\npaths: {'/pets': {get: {description: List pets, tags: [pets], responses: {'200': {description: OK}}}}}\n" + schema + "\n"
				if format == "json" {
					schemaJSON := `"components":{"schemas":{"Pet":{"type":"string","x-team":"pets"}}}`
					if version == "2.0" {
						schemaJSON = `"definitions":{"Pet":{"type":"string","x-team":"pets"}}`
					}
					document = `{"` + field + `":"` + version + `","info":{"title":"Pets","version":"1"},"paths":{"/pets":{"get":{"description":"List pets","responses":{"200":{"description":"OK"}}}}},` + schemaJSON + `}`
				}
				file := filepath.Join(t.TempDir(), "api."+format)
				os.WriteFile(file, []byte(document), 0600)
				startImport(t, m, file)
				wantScreen(t, m, "Pets 1", "1 operation, 1 schema")
				if specs, _ := project.Specifications(root); len(specs) != 0 {
					t.Fatal("preview wrote")
				}
				press(m, "enter")
				wantScreen(t, m, "/pets", "Imported 1 operation")
				// The wide layout previews the selection; enter there shows all of it.
				wantScreen(t, m, "List pets", "Responses")
				press(m, "tab", "enter")
				wantScreen(t, m, "GET /pets · contract", "List pets")
				press(m, "esc")
				browseSchemas(m)
				wantScreen(t, m, "Schemas 1", "Pet")
				press(m, "enter")
				wantScreen(t, m, "Pet", "Fields", "string")
			})
		}
	}
}

func TestInvalidAndCancelledImport(t *testing.T) {
	root := t.TempDir()
	project.Init(root, "Pets", false)
	m := newModel(t, root, 120, 30)
	file := filepath.Join(t.TempDir(), "api.yaml")
	os.WriteFile(file, []byte("swagger: '9.0'\n"), 0600)
	startImport(t, m, file)
	wantScreen(t, m, "Could not import the spec", "supported versions")
	press(m, "esc")
	rejectScreen(t, m, "supported versions")
	if specs, _ := project.Specifications(root); len(specs) != 0 {
		t.Fatal("invalid import wrote")
	}
}

func TestImportRejectsChangedSourceAfterPreview(t *testing.T) {
	root := t.TempDir()
	project.Init(root, "Pets", false)
	m := newModel(t, root, 150, 35)
	dir := t.TempDir()
	file, model := filepath.Join(dir, "api.yaml"), filepath.Join(dir, "model.yaml")
	os.WriteFile(file, []byte("openapi: 3.1.0\ninfo: {title: Pets, version: '1'}\npaths: {}\ncomponents: {schemas: {Pet: {$ref: 'model.yaml#/Pet'}}}\n"), 0600)
	startImport(t, m, file)
	wantScreen(t, m, "missing reference")
	os.WriteFile(model, []byte("Pet: {type: string, x-team: pets}\n"), 0600)
	press(m, "down", "enter")
	wantScreen(t, m, "0 operations, 1 schema")
	os.WriteFile(model, []byte("Pet: {type: integer, x-team: pets}\n"), 0600)
	press(m, "enter")
	wantScreen(t, m, "The source changed since the preview")
	if specs, _ := project.Specifications(root); len(specs) != 0 {
		t.Fatal("changed preview applied")
	}
	press(m, "esc", "esc")
	if specs, _ := project.Specifications(root); len(specs) != 0 {
		t.Fatal("cancel applied")
	}
	startImport(t, m, file)
	press(m, "enter")
	browseSchemas(m)
	press(m, "enter")
	wantScreen(t, m, "integer")
}

func TestEndpointFindAndTagGroups(t *testing.T) {
	root := t.TempDir()
	project.Init(root, "Search", false)
	file := filepath.Join(t.TempDir(), "api.yaml")
	os.WriteFile(file, []byte("openapi: 3.1.0\ninfo: {title: Pets, version: '1'}\npaths:\n  /pets:\n    get: {summary: List pets, tags: [pets, pets], responses: {'200': {description: OK}}}\n    post: {summary: Create pet, responses: {'200': {description: OK}}}\n  /stores:\n    get: {summary: List stores, responses: {'200': {description: OK}}}\n"), 0600)
	if _, err := project.ImportSpecification(root, file, false); err != nil {
		t.Fatal(err)
	}
	m := newModel(t, root, 80, 24)
	// A spec with tags is grouped by them, untagged endpoints last.
	wantScreen(t, m, "Endpoints 3", "pets", "(no tag)")
	if n := strings.Count(screen(m), "List pets"); n != 1 {
		t.Fatalf("an endpoint tagged twice with one tag listed %d times:\n%s", n, screen(m))
	}
	press(m, "/", "p", "t")
	wantScreen(t, m, "/ pt", "/pets")
	press(m, "enter")
	moveTo(t, m, "Create pet")
	press(m, "enter")
	wantScreen(t, m, "from the contract for POST /pets")
	press(m, "esc", "esc", "/", "x", "y", "z")
	wantScreen(t, m, "No endpoints match")
	press(m, "esc")
	wantScreen(t, m, "Endpoints 3")
	press(m, "/")
	typeText(m, "GET")
	wantScreen(t, m, "Endpoints 2 of 3", "/stores")
	rejectScreen(t, m, "POST")
	press(m, "esc", ":")
	typeText(m, "view contract")
	press(m, "enter", "G")
	wantScreen(t, m, "· contract", "End of contract.")
}

func TestSourceApprovalSelectionAndCancellation(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	root := t.TempDir()
	project.Init(root, "Pets", false)
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		switch r.URL.Path {
		case "/docs":
			fmt.Fprint(w, `<script>SwaggerUIBundle({urls:[{name:'First',url:'first.json'},{name:'Second',url:'second.json'}]})</script>`)
		case "/first.json":
			fmt.Fprint(w, `{"openapi":"3.1.0","info":{"title":"First","version":"1"},"paths":{}}`)
		case "/second.json":
			fmt.Fprint(w, `{"openapi":"3.1.0","info":{"title":"Pets","version":"1"},"paths":{"/second":{"get":{"responses":{"200":{"description":"OK"}}}}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	m := newModel(t, root)
	startImport(t, m, server.URL+"/docs")
	if calls != 0 {
		t.Fatal("contacted the origin before approval")
	}
	wantScreen(t, m, server.URL+" is not approved for importing", "› Cancel, don't fetch")
	press(m, "enter")
	if calls != 0 {
		t.Fatal("the default choice fetched")
	}
	wantScreen(t, m, "Import an API", server.URL+"/docs")
	press(m, "esc")
	startImport(t, m, server.URL+"/docs")
	press(m, "down", "enter")
	wantScreen(t, m, "Found 2 specs", "First", "Second")
	press(m, "j", "enter")
	wantScreen(t, m, "Pets 1", "1 operation")
	if specs, _ := project.Specifications(root); len(specs) != 0 {
		t.Fatal("preview wrote")
	}
	press(m, "enter")
	wantScreen(t, m, "/second")
	if specs, _ := project.Specifications(root); len(specs) != 1 {
		t.Fatalf("imported %d sources", len(specs))
	}
}

func TestInvalidDiscoveredSourceOffersRawURL(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	root := t.TempDir()
	project.Init(root, "Pets", false)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/docs" {
			fmt.Fprint(w, `<script>SwaggerUIBundle({url:'invalid.json'})</script>`)
			return
		}
		fmt.Fprint(w, "<html>Authentication required</html>")
	}))
	defer server.Close()
	m := newModel(t, root, 150, 45)
	startImport(t, m, server.URL+"/docs")
	press(m, "down", "enter")
	wantScreen(t, m, "No spec found", "raw JSON/YAML URL", "invalid.json")
	if specs, _ := project.Specifications(root); len(specs) != 0 {
		t.Fatal("failed import wrote")
	}
}

func TestAuthenticatedImportUsesActiveEnvironmentCredential(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	root := t.TempDir()
	s, _ := project.Init(root, "Pets", false)
	const secret = "tui-swagger-secret"
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer "+secret {
			t.Error("missing active environment credential")
		}
		fmt.Fprint(w, `{"openapi":"3.1.0","info":{"title":"Pets","version":"1"},"paths":{}}`)
	}))
	defer server.Close()
	env, _ := s.Resolve("staging")
	env.BaseURLs["api"] = server.URL
	if err := project.SaveEnvironment(root, env.Environment, env.Revision, false, false); err != nil {
		t.Fatal(err)
	}
	project.SelectEnvironment(root, env.ID)
	vault := project.NewCredentials(nil)
	if err := vault.Save(root, env.ID, project.CredentialBinding{Name: "swagger", Kind: "bearer", Module: "api", Destination: server.URL + "/api.json", In: "header", Field: "Authorization"}, secret, true); err != nil {
		t.Fatal(err)
	}
	m := newCredentialModel(t, root, vault)
	startImport(t, m, server.URL+"/api.json")
	if calls != 0 {
		t.Fatal("contacted the origin before approval")
	}
	press(m, "down", "enter")
	wantScreen(t, m, "Pets 1", "0 operations")
	rejectScreen(t, m, secret)
	press(m, "enter")
	if specs, err := project.Specifications(root); err != nil || len(specs) != 1 {
		t.Fatalf("%+v %v", specs, err)
	}
	if _, err := project.CheckCLIAccess(root, env.ID, "api", server.URL); err == nil {
		t.Fatal("source approval conferred request access")
	}
}

func TestContractEditPreviewApplyAndExport(t *testing.T) {
	root := t.TempDir()
	project.Init(root, "Contracts", false)
	file := filepath.Join(t.TempDir(), "api.yaml")
	os.WriteFile(file, []byte("openapi: 3.0.3\ninfo: {title: Contracts, version: '1'}\npaths: {}\n"), 0600)
	s, err := project.ImportSpecification(root, file, false)
	if err != nil {
		t.Fatal(err)
	}
	m := newModel(t, root, 160, 50)
	edit := filepath.Join(t.TempDir(), "edit.yaml")
	os.WriteFile(edit, []byte("kind: schema\naction: create\nsourceId: "+s.ID+"\nrevision: "+s.Revision+"\nimportedEdit: true\nname: Proposed\nvalue: {type: string}\n"), 0600)
	editorScript(t, `cp "`+edit+`" "$1"`)
	press(m, ":")
	typeText(m, "change an endpoint or schema")
	runEditor(t, m, send(m, "enter"))
	wantScreen(t, m, "Apply this contract change?", "create schema")
	if !selected(m, "Keep the contract as it is") {
		t.Fatal("applying is selected first")
	}
	if specs, _ := project.Specifications(root); specs[0].Revision != s.Revision {
		t.Fatal("preview wrote")
	}
	press(m, "down", "enter")
	if specs, _ := project.Specifications(root); len(specs[0].Schemas) != 1 || specs[0].Schemas[0].Name != "Proposed" {
		t.Fatalf("not saved:\n%s", screen(m))
	}
	press(m, ":")
	typeText(m, "copy the contract")
	press(m, "enter")
	wantScreen(t, m, "Contract documents", "Proposed", "rootDocument")
}

func TestContractExportAndRefreshUseSelectedSource(t *testing.T) {
	root := t.TempDir()
	project.Init(root, "Sources", false)
	var files []string
	var sources []project.Specification
	for _, name := range []string{"First", "Second"} {
		file := filepath.Join(t.TempDir(), name+".yaml")
		os.WriteFile(file, []byte("openapi: 3.0.3\ninfo: {title: "+name+", version: '1'}\npaths: {}\ncomponents: {schemas: {"+name+": {type: string}}}\n"), 0600)
		s, err := project.ImportSpecification(root, file, false)
		if err != nil {
			t.Fatal(err)
		}
		files, sources = append(files, file), append(sources, s)
	}
	m := newModel(t, root, 160, 50)
	browseSchemas(m)
	press(m, "j", ":")
	typeText(m, "copy the contract")
	press(m, "enter")
	wantScreen(t, m, "Second.yaml")
	rejectScreen(t, m, "rootDocument: First.yaml")
	press(m, "esc")

	os.WriteFile(files[1], []byte("openapi: 3.0.3\ninfo: {title: Second, version: '1'}\npaths: {'/new': {get: {responses: {'200': {description: OK}}}}}\ncomponents: {schemas: {Second: {type: string}}}\n"), 0600)
	press(m, "R")
	wantScreen(t, m, "Refresh Second", "1 added", "› Keep the current spec")
	if current, _ := project.Specifications(root); current[1].Revision != sources[1].Revision {
		t.Fatal("preview wrote")
	}
	press(m, "enter")
	if current, _ := project.Specifications(root); current[1].Revision != sources[1].Revision {
		t.Fatal("cancel wrote")
	}
	press(m, "R", "down", "enter")
	current, _ := project.Specifications(root)
	if len(current[1].Endpoints) != 1 || current[0].Revision != sources[0].Revision {
		t.Fatal("refresh targeted the wrong source")
	}
	wantScreen(t, m, "✓ Refreshed Second")
}

func TestRefreshBlocksConflictsAndStalePreviews(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		t.Run(map[bool]string{false: "stale", true: "conflict"}[conflict], func(t *testing.T) {
			root := t.TempDir()
			project.Init(root, "Refresh", false)
			file := filepath.Join(t.TempDir(), "api.yaml")
			write := func(kind, version string) {
				os.WriteFile(file, []byte("openapi: 3.0.3\ninfo: {title: Refresh, version: '"+version+"'}\npaths: {}\ncomponents: {schemas: {Value: {type: "+kind+"}}}\n"), 0600)
			}
			write("string", "1")
			s, err := project.ImportSpecification(root, file, false)
			if err != nil {
				t.Fatal(err)
			}
			if conflict {
				if _, err := project.EditContract(root, "schema", "update", project.ContractEdit{SourceID: s.ID, Revision: s.Revision, ImportedEdit: true, Name: "Value", Value: map[string]any{"type": "integer"}}, false); err != nil {
					t.Fatal(err)
				}
				write("boolean", "2")
			} else {
				write("string", "2")
			}
			before, _ := project.Specifications(root)
			m := newModel(t, root, 180, 50)
			press(m, "R")
			if conflict {
				wantScreen(t, m, "This refresh has conflicts")
				rejectScreen(t, m, "Apply refresh")
			} else {
				wantScreen(t, m, "› Keep the current spec", "Apply refresh")
				write("string", "3")
				press(m, "down")
			}
			press(m, "enter")
			if !conflict {
				wantScreen(t, m, "stale", "› Keep the current spec")
				press(m, "enter")
			}
			after, _ := project.Specifications(root)
			if before[0].Revision != after[0].Revision {
				t.Fatal("applied a conflicting or stale preview")
			}
		})
	}
}

func TestRefreshReviewsOperationChangesAndKeepsSavedInputs(t *testing.T) {
	root := t.TempDir()
	if _, err := project.Init(root, "Refresh", false); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "api.yaml")
	write := func(paths string) {
		t.Helper()
		if err := os.WriteFile(file, []byte("openapi: 3.0.3\ninfo: {title: Pets, version: '1'}\npaths:\n"+paths), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(`  /pets: {get: {summary: Before, responses: {'200': {description: OK}}}}
  /stores: {delete: {responses: {'200': {description: OK}}}}
`)
	spec, err := project.ImportSpecification(root, file, false)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := project.SaveCase(root, project.Case{ID: uuid.NewString(), Name: "My store",
		Request: project.RequestDraft{EndpointID: spec.Endpoints[1].ID, Module: spec.ModuleID,
			Method: "DELETE", URL: "/stores", Query: []project.RequestField{{Name: "name", Value: "my-store"}}}}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	write(`  /pets: {get: {summary: After, responses: {'200': {description: OK}}}}
  /photos: {post: {responses: {'200': {description: OK}}}}
`)
	m := newModel(t, root, 120, 36)
	press(m, ":")
	typeText(m, "refresh")
	press(m, "enter")
	wantScreen(t, m, "1 added", "1 removed", "1 changed", "/photos", "/stores", "/pets",
		"summary changed", "Saved inputs are kept", "marked missing", "› Keep the current spec", "Apply refresh — removes 1 operation")
	before, err := project.GetCase(root, saved.ID)
	if err != nil || before.Revision != saved.Revision {
		t.Fatalf("preview changed saved request: %+v, %v", before, err)
	}
	press(m, "down", "enter")
	wantScreen(t, m, "✓ Refreshed Pets: 1 added, 1 removed, 1 changed", "/photos")
	after, err := project.GetCase(root, saved.ID)
	if err != nil || !after.Request.Disconnected || len(after.Request.Query) != 1 || after.Request.Query[0].Value != "my-store" {
		t.Fatalf("refresh lost saved inputs: %+v, %v", after, err)
	}
}

func TestRefreshDiscoversReplacementAfterApproval(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	if _, err := project.Init(root, "Refresh", false); err != nil {
		t.Fatal(err)
	}
	document := func(title, path string) string {
		return fmt.Sprintf(`{"openapi":"3.0.3","info":{"title":%q,"version":"1"},"paths":{%q:{"get":{"responses":{"200":{"description":"OK"}}}}}}`, title, path)
	}
	var replacementCalls atomic.Int32
	replacement := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		replacementCalls.Add(1)
		fmt.Fprint(w, document(strings.TrimPrefix(r.URL.Path, "/"), r.URL.Path))
	}))
	defer replacement.Close()
	var state atomic.Int32
	original := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/docs" {
			if state.Load() == 2 {
				fmt.Fprintf(w, `<script>SwaggerUIBundle({urls:[{url:%q,name:"Pets"},{url:%q,name:"Stores"}]})</script>`, replacement.URL+"/pets", replacement.URL+"/stores")
			} else {
				fmt.Fprint(w, `<script>SwaggerUIBundle({url:"/old.json"})</script>`)
			}
			return
		}
		switch state.Load() {
		case 1:
			fmt.Fprint(w, `<script>SwaggerUIBundle({url: runtimeSpecURL()})</script>`)
		case 2:
			http.NotFound(w, r)
		default:
			fmt.Fprint(w, document("Catalog", "/old"))
		}
	}))
	defer original.Close()
	m := newModel(t, root, 120, 36)
	startImport(t, m, original.URL+"/docs")
	press(m, "down", "enter", "enter")
	before, err := project.Specifications(root)
	if err != nil || len(before) != 1 {
		t.Fatalf("import failed: %v\n%s", err, screen(m))
	}
	state.Store(1)
	press(m, "R")
	wantScreen(t, m, "builds its spec URL with JavaScript", "› Keep the current spec")
	press(m, "enter")
	wantScreen(t, m, "/old")
	state.Store(2)
	press(m, "R")
	wantScreen(t, m, replacement.URL, "› Keep the current spec")
	if replacementCalls.Load() != 0 {
		t.Fatal("fetched replacement before approval")
	}
	press(m, "down", "enter")
	wantScreen(t, m, "Found 2 specs", "Pets", "Stores")
	press(m, "enter")
	wantScreen(t, m, "/old", "/pets", "› Keep the current spec")
	press(m, "enter")
	origins, _, err := project.InspectApprovals(root)
	if err != nil || len(origins) != 1 {
		t.Fatalf("keeping the current spec persisted an approval: %v, %v", origins, err)
	}
	press(m, "R", "down", "enter", "enter", "down", "enter")
	wantScreen(t, m, "✓ Refreshed Catalog", "/pets")
	after, err := project.Specifications(root)
	if err != nil || len(after) != 1 || after[0].ID != before[0].ID || after[0].Location != replacement.URL+"/pets" {
		t.Fatalf("did not refresh in place from the chosen spec: %v, %v", after, err)
	}
}

func TestRefreshEscapeCancelsApplyFetch(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	if _, err := project.Init(root, "Refresh", false); err != nil {
		t.Fatal(err)
	}
	var block atomic.Bool
	started, cancelled := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if block.Load() {
			close(started)
			<-r.Context().Done()
			close(cancelled)
			return
		}
		fmt.Fprint(w, `{"openapi":"3.0.3","info":{"title":"Catalog","version":"1"},"paths":{}}`)
	}))
	defer server.Close()
	m := newModel(t, root)
	startImport(t, m, server.URL)
	press(m, "down", "enter", "enter", "R")
	wantScreen(t, m, "› Keep the current spec")
	before, err := project.Specifications(root)
	if err != nil || len(before) != 1 {
		t.Fatalf("cannot read original source: %v", err)
	}
	block.Store(true)
	press(m, "down")
	cmd := send(m, "enter")
	result := make(chan any, 1)
	go func() { result <- cmd() }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("apply never fetched the source")
	}
	press(m, "esc")
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("escape did not cancel the fetch")
	}
	m.Update(<-result)
	rejectScreen(t, m, "Applying refresh", "Refreshed Catalog")
	after, err := project.Specifications(root)
	if err != nil || len(after) != 1 || after[0].Revision != before[0].Revision {
		t.Fatalf("cancelled apply changed the source: %v", err)
	}
}

func TestImportSummarisesUncheckedSchemaFeatures(t *testing.T) {
	root := t.TempDir()
	project.Init(root, "Sintio", false)
	file := filepath.Join(t.TempDir(), "api.yaml")
	os.WriteFile(file, []byte(`openapi: 3.0.3
info: {title: Sintio, version: '1'}
paths:
  /sessions/{id}:
    get:
      parameters: [{name: id, in: path, required: true, schema: {type: string}}]
      responses:
        '200': {description: OK, content: {application/json: {schema: {oneOf: [{$ref: '#/components/schemas/Card'}, {type: string}]}}}}
  /cards:
    get:
      responses: {'200': {description: OK}}
components:
  schemas:
    Base: {type: object, properties: {id: {type: string}}}
    Card: {allOf: [{$ref: '#/components/schemas/Base'}, {type: object}]}
    Invoice: {allOf: [{$ref: '#/components/schemas/Base'}]}
`), 0600)
	m := newModel(t, root)
	startImport(t, m, file)
	wantScreen(t, m, "Sintio 1", "2 operations, 3 schemas", "Ready to import", "use allOf", "oneOf", "responses are just not checked", "v details")
	rejectScreen(t, m, "Unsupported constraint", "Notes")
	press(m, "v")
	wantScreen(t, m, "Import notes", "schema Invoice", "GET /sessions/{id}  responses/200", "esc back")
	press(m, "esc")
	wantScreen(t, m, "Sintio 1")
	press(m, "enter")
	// One endpoint's contract lists only its own notes.
	moveTo(t, m, "/cards")
	press(m, "tab", "enter")
	wantScreen(t, m, "GET /cards · contract")
	rejectScreen(t, m, "not validated")
	press(m, "esc", "esc")
	moveTo(t, m, "/sessions/{id}")
	press(m, "tab", "enter")
	moveTo(t, m, "200")
	press(m, "enter")
	wantScreen(t, m, "▲ 2 parts of this contract are not validated", "oneOf without a discriminator", "allOf is not supported yet")
	rejectScreen(t, m, "Invoice")
}

func TestEndpointPreviewShowsBodySample(t *testing.T) {
	root := t.TempDir()
	project.Init(root, "Pets", false)
	m := newModel(t, root, 150, 45)
	document := `openapi: 3.0.3
info: {title: Pets, version: '1'}
paths:
  /pets:
    post:
      requestBody:
        required: true
        content: {application/json: {schema: {$ref: '#/components/schemas/Pet'}}}
      responses:
        '201': {description: Created, content: {application/json: {schema: {type: object, properties: {created: {type: string, format: date-time}}}}}}
components:
  schemas:
    Pet:
      type: object
      properties:
        id: {type: integer, readOnly: true}
        nickname: {type: string, format: email}
`
	file := filepath.Join(t.TempDir(), "api.yaml")
	os.WriteFile(file, []byte(document), 0600)
	startImport(t, m, file)
	press(m, "enter")
	wantScreen(t, m, "application/json", `"nickname": "user@example.com"`, `"created": "2026-01-01T00:00:00Z"`)
	if strings.Contains(screen(m), `"id"`) {
		t.Fatal("readOnly field shown in body sample")
	}
}

// clipboardOf runs one key's work and returns the text it put on the clipboard.
func clipboardOf(m *tui.Model, key string) string {
	cmd := send(m, key)
	for depth := 0; cmd != nil && depth < 20; depth++ {
		msg := cmd()
		if strings.Contains(fmt.Sprintf("%T", msg), "lipboard") {
			return fmt.Sprint(msg)
		}
		if msg == nil {
			return ""
		}
		_, cmd = m.Update(msg)
	}
	return ""
}

func TestEndpointListCopiesPathAsListed(t *testing.T) {
	root := t.TempDir()
	project.Init(root, "Pets", false)
	m := newModel(t, root, 150, 45)
	document := "openapi: 3.0.3\ninfo: {title: Pets, version: '1'}\npaths: {'/pets/{id}': {get: {parameters: [{name: id, in: path, required: true, schema: {type: integer}}], responses: {'200': {description: OK}}}}}\n"
	file := filepath.Join(t.TempDir(), "api.yaml")
	os.WriteFile(file, []byte(document), 0600)
	startImport(t, m, file)
	press(m, "enter")
	press(m, "y")
	if got := clipboardOf(m, "enter"); got != "/pets/{id}" {
		t.Fatalf("clipboard %q\n%s", got, screen(m))
	}
	wantScreen(t, m, "Copied Path")
}
