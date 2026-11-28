package tui_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

func TestSavedChecksRejectInvalidPathAndKeepEditsUntilSaved(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `[{"status":"available","details":{"amount":0.1234567890123456789,"symbol":"😀"}},{"status":"pending"}]`)
	}))
	defer server.Close()
	root := workspace(t, server.URL, "staging", false)
	c, err := project.SaveCase(root, project.Case{
		ID: "d0d51917-0649-4ecf-8643-d0e985e6c0f5", Name: "Items",
		Request: project.RequestDraft{Module: "api", Method: "GET", URL: "/items"},
		Validation: map[string]any{"assertions": []any{
			map[string]any{"kind": "status-equals", "value": 200},
			map[string]any{"kind": "header-present", "name": "Content-Type"},
		}},
	}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	m := newModel(t, root, 100, 28)
	moveTo(t, m, "Items")
	press(m, ":")
	moveTo(t, m, "Edit checks…")
	press(m, "enter")
	wantScreen(t, m, "Checks · Items", "Status is 200", "Content-Type is present")
	moveTo(t, m, "Add check…")
	press(m, "enter")
	moveTo(t, m, "JSON path equals")
	press(m, "enter")
	typeText(m, "$[*.status")
	press(m, "tab")
	typeText(m, `"available"`)
	press(m, "enter")
	wantScreen(t, m, "Add check", "missing ]", "$[*].status", "$.items[0].id")
	press(m, "shift+tab", "ctrl+u")
	typeText(m, "$[*].status")
	press(m, "tab", "enter")
	wantScreen(t, m, `$[*].status equals "available"`)
	if got, err := project.GetCase(root, c.ID); err != nil || got.Revision != c.Revision {
		t.Fatalf("editing wrote to disk: %+v, %v", got, err)
	}
	press(m, "ctrl+c")
	wantScreen(t, m, "Quit Reqscope?", "the checks", "Keep working")
	press(m, "enter")
	wantScreen(t, m, "Checks · Items")
	press(m, "esc")
	wantScreen(t, m, "Items has unsaved edits", "the checks")
	press(m, "enter")
	wantScreen(t, m, "Checks · Items")
	press(m, "esc", "down", "enter")
	if got, err := project.GetCase(root, c.ID); err != nil || got.Revision == c.Revision {
		t.Fatalf("saving didn't record the check: %+v, %v", got, err)
	}
	press(m, ":")
	moveTo(t, m, "Edit checks…")
	press(m, "enter")
	wantScreen(t, m, `$[*].status equals "available"`)
	moveTo(t, m, `$[*].status equals "available"`)
	press(m, "enter", "tab", "ctrl+u")
	typeText(m, `available`)
	press(m, "enter")
	wantScreen(t, m, "value must be JSON")
	press(m, "ctrl+u")
	typeText(m, `"pending"`)
	press(m, "enter")
	wantScreen(t, m, `$[*].status equals "pending"`)
	press(m, "esc", "down", "down", "enter", "s")
	wantScreen(t, m, `$[*].status = available failed`)
	press(m, ":")
	moveTo(t, m, "Edit checks…")
	press(m, "enter")
	moveTo(t, m, `$[*].status equals "available"`)
	press(m, "enter", "ctrl+x")
	wantScreen(t, m, "Remove this check?")
	if !selected(m, "Keep editing") {
		t.Fatalf("removal was selected by default:\n%s", screen(m))
	}
	press(m, "down", "enter")
	rejectScreen(t, m, `$[*].status`)
	wantScreen(t, m, "Status is 200", "Content-Type is present")
	moveTo(t, m, "Add check…")
	press(m, "enter")
	moveTo(t, m, "JSON path equals")
	press(m, "enter")
	typeText(m, "$[0].details")
	press(m, "tab")
	typeText(m, `{"amount":0.1234567890123456789,"symbol":"\uD83D\uDE00"}`)
	press(m, "enter", "esc", "down", "enter", "s")
	wantScreen(t, m, "Items: 200")
	rejectScreen(t, m, "check failed")
}

func TestSavedComparisonRulesPreviewDraftAgainstLastTwoRuns(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Date", "Sat, 28 Nov 2026 00:00:00 GMT")
		w.Header().Set("Content-Type", "application/json")
		n := calls.Add(1)
		fmt.Fprintf(w, `[{"updatedAt":%d,"name":"item-%d"}]`, n, min(n, 2))
	}))
	defer server.Close()
	root := workspace(t, server.URL, "staging", false)
	c := saveCase(t, root, "Items", project.RequestDraft{Module: "api", Method: "GET", URL: "/items"})
	for i := range 20 {
		c.ComparisonIgnore.Headers = append(c.ComparisonIgnore.Headers, fmt.Sprintf("X-Ignored-%02d", i))
	}
	c, err := project.SaveCase(root, c.Case, c.Revision, false)
	if err != nil {
		t.Fatal(err)
	}
	m := newModel(t, root, 100, 24)
	openRules := func() {
		press(m, ":")
		moveTo(t, m, "Comparison rules…")
		press(m, "enter")
	}
	openRules()
	wantScreen(t, m, "Run this request twice to see a preview.")
	press(m, "esc")
	for range 3 {
		press(m, "s")
		wantScreen(t, m, "Items: 200")
	}
	openRules()
	wantScreen(t, m, "Without rules   1 difference: json /0/updatedAt", "With rules      1 difference: json /0/updatedAt")
	moveTo(t, m, "Ignore a field…")
	press(m, "enter", "enter")
	typeText(m, "$[*].updatedAt")
	press(m, "enter")
	wantScreen(t, m, "$[*].updatedAt", "Without rules   1 difference: json /0/updatedAt", "With rules      0 differences")
	if got, err := project.GetCase(root, c.ID); err != nil || got.Revision != c.Revision {
		t.Fatalf("preview wrote to disk: %+v, %v", got, err)
	}
	press(m, "esc")
	wantScreen(t, m, "the comparison rules")
	press(m, "down", "enter")
	openRules()
	wantScreen(t, m, "$[*].updatedAt", "With rules      0 differences")
	if got, err := project.GetCase(root, c.ID); err != nil || len(got.ComparisonIgnore.JSONPaths) != 1 {
		t.Fatalf("rule didn't persist: %+v, %v", got, err)
	}
}
