package tui_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
	"github.com/nikhil-sharma-b/reqscope/internal/tui"
)

// Deleting, discarding work and approving are Choice lists with the safe
// option selected; no single key does any of them.
func TestNoDeleteActionHasAKey(t *testing.T) {
	bindings, err := tui.Bindings(tui.KeyConfig{})
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bindings {
		if strings.HasPrefix(b.Action, "delete") && len(b.Keys) > 0 {
			t.Errorf("%s is on %v; deletes belong in the : menu", b.Action, b.Keys)
		}
	}
}

func TestKeysFileForRetiredEnvironmentKeysStillLoads(t *testing.T) {
	root := workspace(t, "https://api.example.test", "staging", false)
	m, err := tui.New(root, tui.KeyConfig{Bindings: map[string][]string{"delete-environment": {"x"}}})
	if err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	wantScreen(t, m, "delete-environment is no longer an action")
}

func TestHistoryDeletesOnlyFromItsMenu(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer server.Close()
	root := workspace(t, server.URL, "staging", false)
	if _, err := project.Send(context.Background(), root, "staging", project.RequestDraft{Module: "api", Method: "GET", URL: "/pets"}, project.SendOptions{Interactive: true}); err != nil {
		t.Fatal(err)
	}
	m := newModel(t, root, 120, 36)
	press(m, "2", "d")
	rejectScreen(t, m, "Delete this run?")
	wantScreen(t, m, "/pets")
	press(m, ":")
	moveTo(t, m, "Delete…")
	press(m, "enter")
	wantScreen(t, m, "Delete this run?", "Delete run — can't be undone")
	if !selected(m, "Keep run") {
		t.Fatal("Keep run is not selected")
	}
}

func TestPruningHistoryIsAChoice(t *testing.T) {
	root := workspace(t, "https://api.example.test", "staging", false)
	m := newModel(t, root, 120, 36)
	press(m, "2", ":")
	typeText(m, "remove unpinned")
	press(m, "enter")
	wantScreen(t, m, "Remove unpinned runs?", "Pinned runs stay.", "Remove unpinned runs — can't be undone")
	if !selected(m, "Keep runs") {
		t.Fatal("Keep runs is not selected")
	}
	press(m, "y")
	wantScreen(t, m, "Remove unpinned runs?")
	press(m, "enter")
	rejectScreen(t, m, "Remove unpinned runs?", "History trimmed")
}

func TestDiscardingEnvironmentEditsIsAChoice(t *testing.T) {
	root := workspace(t, "https://staging.example.test", "staging", false)
	m := newModel(t, root, 120, 36)
	manageEnvironments(t, m)
	moveTo(t, m, "staging")
	press(m, "enter")
	moveTo(t, m, "Base URL and classification…")
	press(m, "enter")
	moveTo(t, m, "Production")
	press(m, "enter", "esc")
	wantScreen(t, m, "Discard changes to staging?", "Discard changes — can't be undone")
	if !selected(m, "Keep editing") {
		t.Fatal("Keep editing is not selected")
	}
	press(m, "y", "enter")
	wantScreen(t, m, "Edit staging", "yes, ask before every send")
	press(m, "esc", "down", "enter")
	rejectScreen(t, m, "Edit staging")
	s, _ := project.Load(root)
	if staging, _ := s.Resolve("staging"); staging.Classification == "production" {
		t.Fatal("discarding saved the change")
	}
}
