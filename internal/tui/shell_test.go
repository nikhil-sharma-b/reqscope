package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

func plainScreen(m *Model) string { return ansi.Strip(m.View().Content) }

func screenLines(m *Model) []string { return strings.Split(plainScreen(m), "\n") }

func mustContain(t *testing.T, s string, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if !strings.Contains(s, text) {
			t.Fatalf("lacks %q:\n%s", text, s)
		}
	}
}

func mustLack(t *testing.T, s string, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if strings.Contains(s, text) {
			t.Fatalf("shows %q:\n%s", text, s)
		}
	}
}

// topEdges is the row holding the panes' top edges and titles.
func topEdges(m *Model) string {
	for _, line := range screenLines(m) {
		if strings.Contains(line, "╭") {
			return line
		}
	}
	return ""
}

func TestHeaderNamesProjectPlacesAndDestination(t *testing.T) {
	m := fixture(t, 3)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	lines := screenLines(m)
	mustContain(t, lines[0], "Petstore", "1 Endpoints", "2 History", "3 Scenarios", "sends to", "● staging", "https://staging.petstore.dev/v2")
	mustLack(t, lines[0], "Saved", "Environments", "4", "5")
	if strings.Trim(lines[1], "─") != "" {
		t.Fatalf("row 2 is not the rule under the header: %q", lines[1])
	}
	keyPress(m, "2")
	if m.tab != historyTab {
		t.Fatalf("2 went to %v", m.tab)
	}
	keyPress(m, "3")
	if m.tab != scenariosTab {
		t.Fatalf("3 went to %v", m.tab)
	}
	// Environments are reached from the command menu; saved requests sit
	// under their endpoints.
	keyPress(m, ":")
	for _, r := range "environments" {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	keyPress(m, "enter")
	if m.tab != envTab {
		t.Fatalf("command menu went to %v", m.tab)
	}
}

func TestHeaderMarksProductionAndBlockedDestinations(t *testing.T) {
	m := fixture(t, 3)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	m.data.snapshot.Environments[0].Classification = "production"
	view := m.View().Content
	lines := strings.Split(view, "\n")
	mustContain(t, ansi.Strip(lines[0]), "▲ PRODUCTION", "https://staging.petstore.dev/v2")
	mustContain(t, lines[0], prod.Render("▲ PRODUCTION"), badStyle.Render("https://staging.petstore.dev/v2"))
	mustContain(t, lines[1], badStyle.Render(strings.Repeat("─", 120)))
	// A destination that cannot be reached says why after the URL.
	m.data.snapshot.Environments[0].Classification = "nonproduction"
	m.data.snapshot.Environments[0].BaseURLs = map[string]string{}
	mustContain(t, screenLines(m)[0], "● staging", "no base URL")
	// Before a project is open there is no header.
	fresh, err := New("", KeyConfig{})
	if err != nil {
		t.Fatal(err)
	}
	fresh.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	mustLack(t, plainScreen(fresh), "1 Endpoints", "sends to")
}

func TestHeaderCompactsInOrderAndKeepsTheEnvironment(t *testing.T) {
	m := fixture(t, 3)
	m.data.snapshot.Environments[0].BaseURLs["pets"] = "https://staging.petstore.dev/a/very/long/base/path/for/the/api/v2"
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	head := screenLines(m)[0]
	mustContain(t, head, "1 Endpoints", " 2 ", " 3", "● staging", "https://", "…", "/v2")
	mustLack(t, head, "sends to", "History", "Scenarios")
	if w := ansi.StringWidth(head); w > 80 {
		t.Fatalf("header is %d columns", w)
	}
	m.data.snapshot.Environments[0].Classification = "production"
	mustContain(t, screenLines(m)[0], "▲ PRODUCTION", "/v2")
}

func TestTabSwitchesPanesAndTitleNamesTheOther(t *testing.T) {
	m := fixture(t, 3)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	top := topEdges(m)
	mustContain(t, top, "Endpoints 3", "tab › Preview")
	keyPress(m, "tab")
	top = topEdges(m)
	mustContain(t, top, "tab › Endpoints")
	mustLack(t, top, "tab › Preview")
	// j now scrolls the preview and leaves the selection alone.
	keyPress(m, "j")
	if e, _ := m.selectedEndpoint(); e.Path != "/pets" || e.Method != "GET" {
		t.Fatalf("j moved the list from the preview: %+v", e)
	}
	keyPress(m, "esc")
	mustContain(t, topEdges(m), "tab › Preview")
	keyPress(m, "j")
	if e, _ := m.selectedEndpoint(); e.Method != "POST" {
		t.Fatalf("esc did not return focus to the list: %+v", e)
	}
	// Below 120 columns one pane shows at a time.
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	top = topEdges(m)
	mustContain(t, top, "Endpoints 3", "tab › Preview")
	if strings.Count(top, "╭") != 1 {
		t.Fatalf("narrow screen shows two panes: %q", top)
	}
	keyPress(m, "tab")
	top = topEdges(m)
	mustContain(t, top, "POST /pets", "tab › Endpoints")
	if strings.Count(top, "╭") != 1 {
		t.Fatalf("narrow screen shows two panes: %q", top)
	}
}

func TestScrolledPaneShowsRangeAndTrack(t *testing.T) {
	m := fixture(t, 60)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	// The tag heading is a row too.
	mustContain(t, plainScreen(m), " of 61", "┃")
}

func TestOldKeysAreGone(t *testing.T) {
	m := fixture(t, 3)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	before := plainScreen(m)
	for _, k := range []string{"h", "l", "z", "4", "5"} {
		keyPress(m, k)
		mustContain(t, plainScreen(m), k+" does nothing here")
	}
	keyPress(m, "space")
	mustLack(t, plainScreen(m), "+request", "+go to")
	keyPress(m, "esc")
	if plainScreen(m) != before {
		t.Fatalf("removed keys changed the screen:\n%s", plainScreen(m))
	}
	for _, id := range []action{"zoom", "pane-left", "pane-right", "next-tab", "previous-tab"} {
		if _, ok := m.keys.byID[id]; ok {
			t.Errorf("%s is still an action", id)
		}
	}
}

func TestEscBacksOutAndNeverQuits(t *testing.T) {
	m := fixture(t, 3)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	keyPress(m, "j")
	keyPress(m, "enter")
	if m.screen != requestScreen {
		t.Fatal("enter did not open the request")
	}
	keyPress(m, "tab")
	if !m.respFocus {
		t.Fatal("tab did not focus the response")
	}
	keyPress(m, "esc")
	if m.respFocus || m.screen != requestScreen {
		t.Fatal("esc from the second pane should return to the first")
	}
	keyPress(m, "esc")
	if m.screen != browseScreen {
		t.Fatal("esc did not leave the request")
	}
	if e, _ := m.selectedEndpoint(); e.Method != "POST" {
		t.Fatalf("closing the request lost the selection that opened it: %+v", e)
	}
	for range 3 {
		_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
		if cmd != nil {
			if _, ok := cmd().(tea.QuitMsg); ok {
				t.Fatal("esc quit")
			}
		}
	}
}

func TestHintBarShowsFewHintsAndOneMessage(t *testing.T) {
	m := fixture(t, 3)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	lines := screenLines(m)
	bar := lines[len(lines)-1]
	mustContain(t, bar, "enter open request", "/ find", "? all keys")
	if n := strings.Count(strings.TrimSpace(bar), "   ") + 1; n > 4 || strings.Contains(bar, "import") {
		t.Fatalf("more than four hints: %q", bar)
	}
	if !strings.HasSuffix(strings.TrimSpace(bar), "? all keys") {
		t.Fatalf("? is not the last hint: %q", bar)
	}
	// At 80 columns a message wins: hints drop from the right, ? stays.
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.fail(errors.New("connection refused: staging.petstore.dev:443 after three attempts"))
	lines = screenLines(m)
	bar = lines[len(lines)-1]
	mustContain(t, bar, "? all keys", "✕ Connection refused")
	mustLack(t, bar, "enter open")
	if ansi.StringWidth(bar) > 80 {
		t.Fatalf("hint bar is %d columns", ansi.StringWidth(bar))
	}
	// A production send hint is drawn as danger.
	m.data.snapshot.Environments[0].Classification = "production"
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	keyPress(m, "enter")
	view := strings.Split(m.View().Content, "\n")
	mustContain(t, view[len(view)-1], badStyle.Bold(true).Render("s"))
}

func TestMessagesClearByToneAndTime(t *testing.T) {
	m := fixture(t, 3)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	now := time.Unix(1000, 0)
	m.now = func() time.Time { return now }
	bar := func() string { l := screenLines(m); return l[len(l)-1] }
	for _, show := range []func(string){m.ok, m.say, m.warn} {
		show("Saved the thing")
		now = now.Add(3 * time.Second)
		m.Update(tickMsg{})
		mustContain(t, bar(), "Saved the thing")
		now = now.Add(1100 * time.Millisecond)
		m.Update(tickMsg{})
		mustLack(t, bar(), "Saved the thing")
	}
	m.ok("first")
	m.warn("second")
	mustContain(t, bar(), "▲ second")
	mustLack(t, bar(), "first")
	keyPress(m, "j")
	mustLack(t, bar(), "second")
	// Danger stays until the next key, however long that takes.
	m.fail(errors.New("request failed"))
	now = now.Add(time.Minute)
	m.Update(tickMsg{})
	mustContain(t, bar(), "✕ Request failed")
	keyPress(m, "k")
	mustLack(t, bar(), "Request failed")
	// Progress stays until done or esc.
	cancelled := false
	m.busy = &busy{label: "Refreshing petstore…", cancel: func() { cancelled = true }}
	now = now.Add(time.Minute)
	m.Update(tickMsg{})
	mustContain(t, bar(), "Refreshing petstore…", "esc to cancel")
	keyPress(m, "esc")
	if !cancelled {
		t.Fatal("esc did not cancel the running job")
	}
}

func dirtyCase(m *Model, name string) {
	d := newDraft("case:"+name, project.RequestDraft{Module: "pets", Method: "GET", URL: "/pets"})
	d.caseRes = &project.CaseResource{Case: project.Case{ID: name, Name: name}}
	d.request.Method = "POST"
	m.drafts[d.key] = d
}

func isQuit(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

func TestQuitAsksOnlyWithUnsavedEdits(t *testing.T) {
	m := fixture(t, 3)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	if _, cmd := m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"}); !isQuit(cmd) {
		t.Fatal("q with nothing unsaved did not quit at once")
	}
	dirtyCase(m, "Items")
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	if isQuit(cmd) {
		t.Fatal("q quit over unsaved edits")
	}
	s := plainScreen(m)
	mustContain(t, s, "Quit Reqscope?", "Unsaved edits:", "Items", "the method", "› Keep working", "Save all and quit", "Discard edits and quit — 1 edit is lost")
	_, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if isQuit(cmd) || m.modal != nil {
		t.Fatal("Keep working did not keep working")
	}
	m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if _, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); !isQuit(cmd) {
		t.Fatal("Discard edits and quit did not quit")
	}
}

func TestChoiceSelectsTheSafeOption(t *testing.T) {
	picked := ""
	c := &choiceModal{title: "Discard changes to this request?", options: []choiceOption{
		{label: "Discard changes", consequence: "can't be undone", destructive: true, run: func(*Model) tea.Cmd { picked = "discard"; return nil }},
		{label: "Keep editing", run: func(*Model) tea.Cmd { picked = "keep"; return nil }},
	}}
	m := fixture(t, 3)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	m.modal = c.open()
	view := m.View().Content
	mustContain(t, ansi.Strip(view), "› Keep editing", "Discard changes — can't be undone")
	mustContain(t, view, warnStyle.Render("can't be undone"))
	for _, k := range []string{"d", "y", "n", "1"} {
		m.Update(tea.KeyPressMsg{Code: rune(k[0]), Text: k})
	}
	if picked != "" || m.modal == nil {
		t.Fatalf("a letter picked %q", picked)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if picked != "keep" {
		t.Fatalf("enter picked %q", picked)
	}
}

func TestTooSmallScreenRestoresExactlyAfterResize(t *testing.T) {
	m := fixture(t, 3)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	keyPress(m, "j")
	keyPress(m, "enter")
	m.commitEdit(m.req, "add:query", "limit=5")
	keyPress(m, "tab")
	cancelled := false
	m.busy = &busy{label: "Sending GET request…", cancel: func() { cancelled = true }}
	m.fail(errors.New("the server said no"))
	before := plainScreen(m)
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 18})
	s := plainScreen(m)
	mustContain(t, s, "Terminal too small", "60 × 18 now", "needs at least 80 × 24", "q quit")
	mustLack(t, s, "Endpoints", "staging")
	for _, k := range []string{"j", "tab", "s", "esc"} {
		keyPress(m, k)
	}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	if after := plainScreen(m); after != before {
		t.Fatalf("resize changed the screen:\nbefore\n%s\nafter\n%s", before, after)
	}
	if cancelled || m.busy == nil {
		t.Fatal("a resize cancelled the running request")
	}
	m.busy = nil
	dirtyCase(m, "Items")
	m.Update(tea.WindowSizeMsg{Width: 79, Height: 24})
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	if isQuit(cmd) {
		t.Fatal("q on the too-small screen skipped the unsaved question")
	}
	mustContain(t, plainScreen(m), "Keep working")
}

func TestKeysFileWithLeaderStillLoads(t *testing.T) {
	k, err := newKeymap(KeyConfig{Leader: "space", Bindings: map[string][]string{"help": {"K"}, "zoom": {"Z"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(k.notes) == 0 || !strings.Contains(strings.Join(k.notes, " "), "leader is no longer used") {
		t.Fatalf("no note about the leader: %v", k.notes)
	}
	if k.key(actHelp) != "K" {
		t.Fatalf("help is on %q", k.key(actHelp))
	}
	m := fixture(t, 3)
	m.keys = k
	m.noteKeys()
	if !strings.Contains(m.flash.text, "leader is no longer used") {
		t.Fatalf("no message about the leader: %q", m.flash.text)
	}
}
