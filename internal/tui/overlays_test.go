package tui_test

import (
	"strings"
	"testing"

	"github.com/nikhil-sharma-b/reqscope/internal/project"
	"github.com/nikhil-sharma-b/reqscope/internal/tui"
)

// overlayWorkspace has three environments with base URLs, staging in use.
func overlayWorkspace(t *testing.T) string {
	t.Helper()
	root := workspace(t, "https://staging.example.com/v1", "staging", false)
	s, _ := project.Load(root)
	for name, url := range map[string]string{"local": "http://localhost:8080", "production": "https://api.example.com/v1"} {
		e, _ := s.Resolve(name)
		e.BaseURLs["api"] = url
		if err := project.SaveEnvironment(root, e.Environment, e.Revision, false, false); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// boxRows are the first and last rows of the overlay titled title: the row
// with its top edge, and the row with the bottom corner under it.
func boxRows(t *testing.T, view, title string) (int, int) {
	t.Helper()
	lines := strings.Split(view, "\n")
	for i, line := range lines {
		at := strings.Index(line, "╭─"+title)
		if at < 0 {
			continue
		}
		col := len([]rune(line[:at]))
		for j := i + 1; j < len(lines); j++ {
			if r := []rune(lines[j]); col < len(r) && r[col] == '╰' {
				return i, j
			}
		}
	}
	t.Fatalf("no %q overlay:\n%s", title, view)
	return 0, 0
}

func TestCommandMenuGroupsFiltersAndClears(t *testing.T) {
	m := newModel(t, overlayWorkspace(t), 120, 40)
	for _, open := range []string{":", "ctrl+p"} {
		press(m, open)
		wantScreen(t, m, "Commands", "This screen", "Go to", "Project", "enter run", "esc close")
		view := screen(m)
		here, goTo, proj := strings.Index(view, "This screen"), strings.Index(view, "Go to"), strings.Index(view, "Project")
		if !(here < goTo && goTo < proj) {
			t.Fatalf("groups out of order:\n%s", view)
		}
		// A command's key shows on the right; one without a key shows none.
		if !hasLineEnding(m, "Import an OpenAPI, Swagger or Postman spec", "i") || !hasLineEnding(m, "Choose environment…", "e") {
			t.Fatalf("keys missing on the right:\n%s", view)
		}
		wantCentred(t, m, "Commands")
		press(m, "esc")
		rejectScreen(t, m, "Commands")
	}
	press(m, ":")
	typeText(m, "reload")
	wantScreen(t, m, "Reload the project files", "esc clear")
	rejectScreen(t, m, "Import an OpenAPI, Swagger or Postman spec", "Go to")
	// Typing reaches other screens' commands, under their screen's name.
	press(m, "ctrl+u")
	typeText(m, "pin or unpin")
	wantScreen(t, m, "History", "Pin or unpin the run")
	press(m, "ctrl+u")
	typeText(m, "xyz")
	wantScreen(t, m, "No commands match “xyz”", "Try a word from the action")
	// esc clears the search first, then closes.
	press(m, "esc")
	wantScreen(t, m, "Commands", "This screen")
	rejectScreen(t, m, "xyz")
	press(m, "esc")
	rejectScreen(t, m, "Commands")
	// Enter runs the selection.
	press(m, ":")
	typeText(m, "go to history")
	press(m, "enter")
	wantScreen(t, m, "No runs yet")
	rejectScreen(t, m, "Commands")
}

func TestKeysHelpShowsThisScreenThenEverywhere(t *testing.T) {
	m := newModel(t, overlayWorkspace(t), 120, 40)
	press(m, "?")
	wantScreen(t, m, "Keys · Endpoints", "This screen", "Everywhere", "esc close")
	wantCentred(t, m, "Keys · Endpoints")
	view := screen(m)
	if strings.Index(view, "This screen") > strings.Index(view, "Everywhere") {
		t.Fatalf("global keys come first:\n%s", view)
	}
	// What the hint bar leaves out is here: refresh has no hint.
	wantScreen(t, m, "Refresh the API source", "Go back, close or cancel")
	// Read-only: keys do nothing but scroll and close, and no second
	// overlay opens on top.
	press(m, ":")
	rejectScreen(t, m, "Commands")
	wantScreen(t, m, "Keys · Endpoints")
	press(m, "esc")
	rejectScreen(t, m, "Keys ·")
	press(m, "2", "?")
	wantScreen(t, m, "Keys · History", "Pin or unpin the run")
}

func TestEnvironmentPickerSwitchesAndUpdatesTheHeader(t *testing.T) {
	m := newModel(t, overlayWorkspace(t), 120, 40)
	head := func() string { return strings.Split(screen(m), "\n")[0] }
	if h := head(); !strings.Contains(h, "● staging") || !strings.Contains(h, "https://staging.example.com/v1") {
		t.Fatalf("header: %q", h)
	}
	press(m, "e")
	wantScreen(t, m, "Send requests to", "http://localhost:8080", "https://api.example.com/v1", "production ▲", "in use", "enter switch", "esc close")
	wantCentred(t, m, "Send requests to")
	if !selected(m, "staging") {
		t.Fatalf("current environment is not selected:\n%s", screen(m))
	}
	// Manage environments… is the last row.
	var last string
	for _, line := range rows(m) {
		if strings.Contains(line, "staging") || strings.Contains(line, "local") || strings.Contains(line, "production ▲") || strings.Contains(line, "Manage environments…") {
			last = line
		}
	}
	if !strings.Contains(last, "Manage environments…") {
		t.Fatalf("Manage environments… is not last:\n%s", screen(m))
	}
	moveTo(t, m, "production")
	press(m, "enter")
	rejectScreen(t, m, "Send requests to")
	if h := head(); !strings.Contains(h, "▲ PRODUCTION") || !strings.Contains(h, "https://api.example.com/v1") {
		t.Fatalf("header did not switch: %q", h)
	}
	wantScreen(t, m, "Now sending to production")
	// esc closes without switching.
	press(m, "e", "up", "esc")
	if h := head(); !strings.Contains(h, "▲ PRODUCTION") {
		t.Fatalf("esc switched: %q", h)
	}
	// Manage environments… goes to Environments.
	press(m, "e")
	moveTo(t, m, "Manage environments…")
	press(m, "enter")
	wantScreen(t, m, "Environments", "New environment…")
}

// wantCentred checks there is as much room above the overlay as below it,
// within a row.
func wantCentred(t *testing.T, m *tui.Model, title string) {
	t.Helper()
	top, bottom := boxRows(t, screen(m), title)
	if above, below := top, len(rows(m))-1-bottom; above-below > 1 || below-above > 1 {
		t.Fatalf("not centred: %d rows above, %d below:\n%s", above, below, screen(m))
	}
}

// rows is the screen split into rows.
func rows(m *tui.Model) []string { return strings.Split(screen(m), "\n") }

// hasLineEnding reports whether a row holds label with key as the last
// thing inside the overlay's frame.
func hasLineEnding(m *tui.Model, label, key string) bool {
	for _, line := range rows(m) {
		if !strings.Contains(line, label) {
			continue
		}
		inner := strings.Split(line, "│")
		for _, part := range inner {
			if strings.Contains(part, label) && strings.HasSuffix(strings.TrimSpace(part), " "+key) {
				return true
			}
		}
	}
	return false
}
