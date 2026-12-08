package tui_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

func TestImportWelcomeRejectsUnsafeSourceAt80Columns(t *testing.T) {
	root := t.TempDir()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	defer server.Close()
	m := newModel(t, root, 80, 24)
	press(m, "enter")
	wantScreen(t, m, "\n  Import an API spec", "URL or file", "tab choose a file")
	rejectScreen(t, m, "1 Endpoints")
	typeText(m, server.URL+"/openapi.json?sig=example")
	press(m, "enter")
	wantScreen(t, m, "✕ remove sig")
	if calls.Load() != 0 {
		t.Fatal("rejected URL was fetched")
	}
	if _, err := os.Stat(filepath.Join(root, "reqscope.yaml")); !os.IsNotExist(err) {
		t.Fatalf("manifest exists before import: %v", err)
	}
	for _, input := range []struct{ value, reason string }{
		{"https://user:password@example.test/spec", "remove user info"},
		{server.URL + "/openapi.json#summary", "remove the #fragment"},
	} {
		press(m, "ctrl+u")
		typeText(m, input.value)
		press(m, "enter")
		wantScreen(t, m, "✕ "+input.reason)
	}
	if calls.Load() != 0 {
		t.Fatal("rejected URLs were fetched")
	}
}

func TestImportWelcomePausesAtSecondOriginAndRemembersApprovalsAfterSave(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	root := t.TempDir()
	var pageCalls, specCalls atomic.Int32
	spec := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		specCalls.Add(1)
		fmt.Fprint(w, `{"openapi":"3.1.0","info":{"title":"Catalog","version":"1"},"paths":{"/items":{"get":{"responses":{"200":{"description":"OK"}}}}}}`)
	}))
	defer spec.Close()
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		pageCalls.Add(1)
		fmt.Fprintf(w, `<script>SwaggerUIBundle({url:%q})</script>`, spec.URL+"/openapi.json")
	}))
	defer page.Close()
	m := newModel(t, root, 80, 24)
	t.Cleanup(m.Close)
	press(m, "enter")
	typeText(m, page.URL+"/docs")
	press(m, "enter", "down", "enter")
	wantScreen(t, m, spec.URL, "› Stop the import", "1 resource visited")
	if pageCalls.Load() != 1 || specCalls.Load() != 0 {
		t.Fatalf("before second approval: page=%d, spec=%d", pageCalls.Load(), specCalls.Load())
	}
	press(m, "down", "enter")
	wantScreen(t, m, "Catalog 1", "1 operation", "Import and set up the project")
	rejectScreen(t, m, "1 Endpoints")
	if _, err := os.Stat(filepath.Join(root, "reqscope.yaml")); !os.IsNotExist(err) {
		t.Fatalf("manifest exists before accepting the preview: %v", err)
	}
	if pageCalls.Load() != 1 {
		t.Fatal("approval restarted discovery")
	}
	press(m, "enter")
	wantScreen(t, m, "/items", "✓ Imported 1 operation")
	approved, _, err := project.InspectApprovals(root)
	if err != nil || len(approved) != 2 {
		t.Fatalf("expected two remembered origins, got %v: %v", approved, err)
	}
}

func TestImportDiscoveryEscapeCancelsAnInFlightFetch(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	root := t.TempDir()
	started, cancelled := make(chan struct{}), make(chan struct{})
	spec := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(cancelled)
	}))
	defer spec.Close()
	m := newModel(t, root)
	defer m.Close()
	press(m, "enter")
	typeText(m, spec.URL+"/docs")
	press(m, "enter", "down")
	cmd := send(m, "enter")
	result := make(chan any, 1)
	go func() { result <- cmd() }()
	wait := func(signal <-chan struct{}) {
		t.Helper()
		select {
		case <-signal:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for the fetch")
		}
	}
	wait(started)
	wantScreen(t, m, "Looking for the spec", "0 resources visited", "esc cancel")
	press(m, "esc")
	wait(cancelled)
	if msg := <-result; msg != nil {
		m.Update(msg)
	}
	wantScreen(t, m, "Import an API spec", spec.URL+"/docs")
}

func TestImportDynamicSwaggerUIExplainsFailure(t *testing.T) {
	root := t.TempDir()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<script>SwaggerUIBundle({url:buildURL()})</script>`)
	}))
	defer server.Close()
	m := newModel(t, root, 80, 24)
	press(m, "enter")
	typeText(m, server.URL+"/docs")
	press(m, "enter", "down", "enter")
	wantScreen(t, m, "builds its spec URL with JavaScript", "Reqscope does not run page scripts", "› Paste the raw spec URL")
	rejectScreen(t, m, "1 Endpoints")
}

func TestImportDiscoveryExplainsItsDepthLimit(t *testing.T) {
	root := t.TempDir()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"configUrl":"/level-%d"}`, calls.Add(1))
	}))
	defer server.Close()
	m := newModel(t, root, 80, 24)
	press(m, "enter")
	typeText(m, server.URL+"/docs")
	press(m, "enter", "down", "enter")
	wantScreen(t, m, "Import stopped: too many resources", "discovery depth limit exceeded", "9 resources visited", "› Paste the raw spec URL")
	if calls.Load() != 9 {
		t.Fatalf("unexpected fetch count: %d", calls.Load())
	}
}

func TestImportExplainsReferenceCycleAndSize(t *testing.T) {
	for _, tc := range []struct{ file, contents, problem string }{
		{"cycle.yaml", "openapi: 3.1.0\ninfo: {title: Pets, version: '1'}\npaths: {}\ncomponents: {schemas: {Pet: {$ref: '#/components/schemas/Pet'}}}\n", "references form a loop"},
		{"large.yaml", "", "The spec is too large"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			root := t.TempDir()
			file := filepath.Join(root, tc.file)
			if err := os.WriteFile(file, []byte(tc.contents), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.contents == "" {
				if err := os.Truncate(file, 10*1024*1024+1); err != nil {
					t.Fatal(err)
				}
			}
			m := newModel(t, root, 80, 24)
			press(m, "enter")
			typeText(m, tc.file)
			press(m, "enter")
			wantScreen(t, m, tc.problem, "› Cancel import")
			press(m, "esc")
			wantScreen(t, m, "Import an API spec", tc.file)
		})
	}
}

func TestWelcomeImportSetupFailureCanBeRetried(t *testing.T) {
	root := t.TempDir()
	ignore := filepath.Join(root, ".gitignore")
	if err := os.Mkdir(ignore, 0700); err != nil {
		t.Fatal(err)
	}
	data := []byte(`{"openapi":"3.1.0","info":{"title":"Pets","version":"1"},"paths":{}}`)
	if err := os.WriteFile(filepath.Join(root, "api.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	m := newModel(t, root)
	defer m.Close()
	press(m, "enter")
	typeText(m, "api.json")
	press(m, "enter", "enter")
	wantScreen(t, m, "Could not import the spec", ".gitignore", "Try again")
	if _, err := os.Stat(filepath.Join(root, "reqscope.yaml")); !os.IsNotExist(err) {
		t.Fatalf("setup failure left a manifest: %v", err)
	}
	if err := os.Remove(ignore); err != nil {
		t.Fatal(err)
	}
	press(m, "down", "enter", "enter")
	wantScreen(t, m, "1 Endpoints", "✓ Imported 0 operations")
}

func TestImportPostmanCollectionFromFile(t *testing.T) {
	root := t.TempDir()
	data := []byte(`{"info":{"name":"Shop","schema":"https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},
		"item":[{"name":"Ping","request":{"method":"GET","url":"https://shop.example.com/ping"}}]}`)
	if err := os.WriteFile(filepath.Join(root, "shop.postman_collection.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	m := newModel(t, root, 80, 24)
	defer m.Close()
	press(m, "enter")
	typeText(m, "shop.postman_collection.json")
	press(m, "enter")
	wantScreen(t, m, "Postman Collection v2.1", "1 operation", "Import and set up the project")
	press(m, "enter")
	wantScreen(t, m, "1 Endpoints", "/ping", "✓ Imported 1 operation")
}
