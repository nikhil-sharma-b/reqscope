package tui

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/google/uuid"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

// A saved request lives under its endpoint on Endpoints. Its actions are in
// its : menu; s runs it as saved. Edits to one are kept for the session and
// marked on its row, and leaving or quitting asks before they are lost.

// actionsMenu is the : menu: the actions of the request or saved request in
// front of the person, or every command elsewhere. Typing in an actions menu
// searches every command instead.
func (m *Model) actionsMenu() modal {
	switch {
	case m.envs != nil:
		if e, name, ok := m.envs.selectedVariable(m); ok {
			return m.variableMenu(e, name)
		}
		return m.commandMenu()
	case m.screen == requestScreen && m.req != nil:
		return m.requestMenu(m.req)
	case m.context() == "saved":
		if c, ok := m.selectedCase(); ok {
			return m.savedMenu(c)
		}
	case m.scen != nil:
		return m.scenarioEditorMenu()
	case m.screen == browseScreen && m.place == scenariosPlace:
		if s, ok := m.selectedScenario(); ok {
			return m.scenarioMenu(s)
		}
	case m.place == historyPlace:
		if r, ok := m.selectedRun(); ok {
			return m.runActions(r, nil)
		}
	}
	return m.commandMenu()
}

// allCommands closes an actions menu on the command search.
func allCommands() choiceOption {
	return choiceOption{label: "All commands…", gap: true, run: func(m *Model) tea.Cmd {
		m.modal = m.commandMenu()
		return nil
	}}
}

// searchCommands sends a key typed in an actions menu to the command search.
func searchCommands(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	menu := m.commandMenu()
	m.modal = menu
	return menu.update(m, msg)
}

// requestMenu is the : menu on a request (S3): save it, copy its URL, or go
// back to what the contract gives.
func (m *Model) requestMenu(d *draft) modal {
	method, _ := m.caseRoute(d.request)
	_, linked := m.data.endpoints[d.request.EndpointID]
	c := &choiceModal{title: method + " " + m.filledPath(d), other: searchCommands}
	if d.step != nil {
		c.lines = []string{quiet.Render(fmt.Sprintf("Step %d of %s · changes are kept as you make them", d.stepNumber(), d.step.editor.s.Name))}
		c.options = []choiceOption{{label: "Back to the scenario", meta: "esc", run: func(m *Model) tea.Cmd { return m.back() }}}
		if linked {
			c.options = append(c.options, choiceOption{label: "Reset to contract", consequence: "clears your edits", destructive: true,
				run: func(m *Model) tea.Cmd { return m.do(actClearRequest) }})
		}
	} else if d.caseRes == nil {
		subtitle, where := "Unsaved new request", "  adds it to the project"
		reset := choiceOption{label: "Clear the request", consequence: "clears your edits", destructive: true,
			run: func(m *Model) tea.Cmd { return m.do(actClearRequest) }}
		if linked {
			subtitle, where, reset.label = "Unsaved request from the contract", "  adds it under its endpoint", "Reset to contract"
		}
		c.lines = []string{quiet.Render(subtitle)}
		c.options = []choiceOption{
			{label: "Save request…", tag: where, run: func(m *Model) tea.Cmd { m.startNaming(d); return nil }},
			reset,
		}
	} else {
		subtitle := "Saved request · " + caseFile(d.caseRes.ID)
		if d.dirty() {
			subtitle += " · edited"
		}
		c.lines = []string{quiet.Render(subtitle)}
		if d.dirty() {
			c.options = append(c.options, choiceOption{label: "Save changes", meta: displayKey(m.keys.key(actSave)),
				run: func(m *Model) tea.Cmd { return m.save(d, false) }})
		}
		c.options = append(c.options,
			choiceOption{label: "Save as a new request…", run: func(m *Model) tea.Cmd { m.startNaming(d); return nil }},
			choiceOption{label: "Edit checks…", run: func(m *Model) tea.Cmd { m.showChecks(d); return nil }},
			choiceOption{label: "Comparison rules…", run: func(m *Model) tea.Cmd { m.showRules(d); return nil }})
		if d.dirty() {
			c.options = append(c.options, choiceOption{label: "Discard changes", consequence: lostEdits(len(m.changes(d))), destructive: true,
				run: func(m *Model) tea.Cmd { return m.do(actReloadCase) }})
		}
	}
	if m.needsSignIn(d) {
		c.options = append([]choiceOption{{label: "Sign in…", tag: "  then send again", run: func(m *Model) tea.Cmd { m.openSignIn(""); return nil }}}, c.options...)
	}
	c.options = append(c.options, allCommands())
	return c.open()
}

// savedMenu is the : menu on a saved request's row (S9).
func (m *Model) savedMenu(c project.CaseResource) modal {
	current := c.Case
	if d := m.drafts["case:"+c.ID]; d != nil {
		current = d.workingCase()
	}
	do := func(id action) func(m *Model) tea.Cmd { return func(m *Model) tea.Cmd { return m.do(id) } }
	return (&choiceModal{title: c.Name, other: searchCommands,
		lines: []string{quiet.Render(m.routeName(c.Request)), quiet.Render(caseFile(c.ID))},
		options: []choiceOption{
			{label: "Run", meta: displayKey(m.keys.key(actRunCase)), run: do(actRunCase)},
			{label: "Edit checks…", meta: fmt.Sprint(len(caseChecks(current.Validation))), run: func(m *Model) tea.Cmd {
				m.showChecks(m.caseDraft(c))
				return nil
			}},
			{label: "Comparison rules…", meta: fmt.Sprintf("%d ignored", len(ignoredFields(current.ComparisonIgnore))), run: func(m *Model) tea.Cmd {
				m.showRules(m.caseDraft(c))
				return nil
			}},
			{label: "Duplicate", run: do(actDuplicateCase)},
			{label: "Delete…", run: do(actDeleteCase)},
			{label: "Edit request details…", run: do(actEditCase)},
			allCommands(),
		}}).open()
}

// caseFile is where a saved request is kept, relative to the project.
func caseFile(id string) string { return "cases/" + id + ".yaml" }

// routeName names the endpoint a request is saved under: its operation, or
// its own method and path when it follows none.
func (m *Model) routeName(r project.RequestDraft) string {
	if ep, ok := m.data.endpoints[r.EndpointID]; ok {
		return ep.Method + " " + ep.Path
	}
	method, path := m.caseRoute(r)
	return method + " " + path
}

// sameEndpoint is true when two requests are saved under the same endpoint.
func sameEndpoint(a, b project.RequestDraft) bool {
	if a.EndpointID != "" || b.EndpointID != "" {
		return a.EndpointID == b.EndpointID
	}
	return a.Module == b.Module && strings.EqualFold(a.Method, b.Method) && a.URL == b.URL
}

// nameTaken reports whether another saved request under r's endpoint has
// name already. Names are unique per endpoint, whatever their case.
func nameTaken(cases []project.CaseResource, name string, r project.RequestDraft, except string) bool {
	name = strings.TrimSpace(name)
	for _, c := range cases {
		if c.ID != except && sameEndpoint(c.Request, r) && strings.EqualFold(strings.TrimSpace(c.Name), name) {
			return true
		}
	}
	return false
}

// numbered matches the " (2)" a duplicate's name ends with.
var numbered = regexp.MustCompile(` \((\d+)\)$`)

// freeName is name, or name (2), (3)… when it is taken under r's endpoint
// among cases.
func freeName(cases []project.CaseResource, name string, r project.RequestDraft) string {
	if !nameTaken(cases, name, r, "") {
		return name
	}
	base := numbered.ReplaceAllString(name, "")
	for n := 2; ; n++ {
		if next := base + " (" + strconv.Itoa(n) + ")"; !nameTaken(cases, next, r, "") {
			return next
		}
	}
}

// startNaming names a request before it is saved, in the request line's
// state slot (R21). A saved request is saved as a new one.
func (m *Model) startNaming(d *draft) {
	name := d.label
	if e, ok := m.data.endpoints[d.request.EndpointID]; ok {
		if summary, _ := e.Operation["summary"].(string); summary != "" {
			name = summary
		}
	}
	if d.caseRes != nil {
		name = d.title()
	}
	d.editing, d.finding = nil, false
	d.naming, d.nameErr, d.nameClash = newInput(freeName(m.data.cases, name, d.request), "name"), "", false
	m.show(d)
}

// namingKey takes keys while a request is being named: enter saves, esc
// gives up, and anything else edits the name.
func (m *Model) namingKey(d *draft, msg tea.KeyPressMsg) {
	switch msg.String() {
	case "enter":
		m.saveNamed(d)
	case "esc":
		d.naming, d.nameErr, d.nameClash = nil, "", false
	default:
		if d.naming.update(msg) {
			d.nameErr, d.nameClash = "", false
		}
	}
}

// saveNamed saves the request under the typed name, unless another saved
// request under its endpoint has it; that is an error on the line, never an
// overwrite (S5).
func (m *Model) saveNamed(d *draft) {
	name := strings.TrimSpace(d.naming.String())
	if name == "" {
		d.nameErr = "give it a name"
		return
	}
	cases, err := project.Cases(m.root)
	if err != nil {
		m.fail(err)
		return
	}
	if nameTaken(cases, name, d.request, "") {
		d.nameErr, d.nameClash = "already used for "+m.routeName(d.request), true
		return
	}
	c := project.Case{ID: uuid.NewString(), Name: name, Request: project.CloneDraft(d.request)}
	if d.caseRes != nil {
		current := d.workingCase()
		c.Validation, c.ComparisonIgnore = current.Validation, current.ComparisonIgnore
	}
	saved, err := project.SaveCase(m.root, c, "", false)
	if err != nil {
		m.fail(err)
		return
	}
	d.naming, d.nameErr, d.nameClash = nil, "", false
	m.sync()
	nd := newDraft("case:"+saved.ID, saved.Request)
	m.loadCase(nd, saved)
	nd.exchange, nd.view, nd.sendErr = d.exchange, d.view, d.sendErr
	m.drafts[nd.key] = nd
	m.show(nd)
	m.ok("Saved")
}

// namingSlot is the request line's state slot while the request is named.
func (m *Model) namingSlot(d *draft) string {
	in := d.naming
	slot := quiet.Render("name: ") + in.view(max(12, min(32, ansi.StringWidth(in.String())+1)), true)
	if d.nameErr != "" {
		slot += "  " + badStyle.Render("✕ "+d.nameErr)
	}
	return slot
}

// namingNote is what the response pane says while the request is named.
func (m *Model) namingNote(d *draft) []string {
	lines := []string{"Saving keeps this request in the project."}
	if _, ok := m.data.endpoints[d.request.EndpointID]; ok {
		lines = []string{"Saving keeps this request under", m.routeName(d.request) + " in Endpoints."}
	}
	if d.nameClash {
		lines = append(lines, "", warnStyle.Render("Names are unique per endpoint. Pick another name."))
	}
	return lines
}

// runCase sends a saved request as saved, whatever edits its draft holds,
// without leaving Endpoints (S11). The result lands on its row and in the
// hint bar.
func (m *Model) runCase(c project.CaseResource) tea.Cmd {
	d := newDraft(runKey(c.ID), c.Request)
	m.loadCase(d, c)
	m.drafts[d.key] = d
	return m.sendDraft(d)
}

// runKey is the draft a saved request is run from; it holds the saved
// version and is never edited.
func runKey(id string) string { return "run:" + id }

// failedCheckText says which of a saved request's checks failed.
func failedCheckText(validation map[string]any, checks []project.CheckResult) string {
	items, _ := validation["assertions"].([]any)
	var failed []string
	for i, check := range checks {
		if check.Outcome != "failed" {
			continue
		}
		label := check.Message
		if label == "" && i < len(items) {
			a, _ := items[i].(map[string]any)
			pair := assertionCheck(a)
			label = strings.TrimSpace(pair[0] + " " + pair[1])
		}
		if label == "" {
			label = check.Kind
		}
		failed = append(failed, label)
	}
	switch len(failed) {
	case 0:
		return ""
	case 1:
		return failed[0] + " failed"
	}
	return fmt.Sprintf("%s failed, and %d more", failed[0], len(failed)-1)
}

// duplicateCase copies a saved request under the same endpoint with the
// next free name, and selects the copy (S12).
func (m *Model) duplicateCase(c project.CaseResource) {
	cases, err := project.Cases(m.root)
	if err != nil {
		m.fail(err)
		return
	}
	dup, err := project.DuplicateCase(m.root, c.ID, freeName(cases, c.Name, c.Request), false)
	if err != nil {
		m.fail(err)
		return
	}
	m.sync()
	m.selectCase(dup.ID)
	m.detailFocus = false
	m.ok("Duplicated as " + dup.Name)
}

// confirmDeleteCase asks before deleting a saved request, naming what goes
// with it, with Keep selected (S10). Scenarios that use it stop the delete,
// so they are named instead.
func (m *Model) confirmDeleteCase(c project.CaseResource) {
	refs, err := project.CaseReferences(m.root, c.ID)
	if err != nil {
		m.fail(err)
		return
	}
	keep := choiceOption{label: "Keep " + c.Name}
	if len(refs) > 0 {
		lines := []string{"These scenarios run it:"}
		for _, name := range m.scenarioNames(refs) {
			lines = append(lines, "  "+name)
		}
		lines = append(lines, "", "Take it out of them before deleting it.")
		m.modal = (&choiceModal{title: "Delete " + c.Name + "?", lines: lines, options: []choiceOption{keep,
			{label: "Go to Scenarios", run: func(m *Model) tea.Cmd { m.goToPlace(scenariosPlace); return nil }}}}).open()
		return
	}
	lines := []string{"This removes:", "  " + caseFile(c.ID)}
	if extras := caseExtras(c); extras != "" {
		lines = append(lines, "  "+extras)
	}
	if d := m.drafts["case:"+c.ID]; d != nil && d.dirty() {
		lines = append(lines, "  your unsaved edits")
	}
	lines = append(lines, "History keeps its past runs.")
	m.modal = (&choiceModal{title: "Delete " + c.Name + "?", lines: lines, options: []choiceOption{keep,
		{label: "Delete " + c.Name, consequence: "can't be undone", destructive: true, run: func(m *Model) tea.Cmd {
			if _, err := project.DeleteCase(m.root, c.ID, c.Revision, false); err != nil {
				m.fail(err)
				return nil
			}
			for _, key := range []string{"case:" + c.ID, runKey(c.ID)} {
				if d := m.drafts[key]; d != nil {
					delete(m.drafts, key)
					if m.req == d {
						m.req = nil
					}
				}
			}
			m.sync()
			m.ok("Deleted " + c.Name)
			return nil
		}}}}).open()
}

// caseExtras counts what a saved request holds besides the request: its
// checks and comparison rules.
func caseExtras(c project.CaseResource) string {
	var parts []string
	if n := len(caseChecks(c.Validation)); n > 0 {
		parts = append(parts, fmt.Sprintf("%d check%s", n, plural(n, "", "s")))
	}
	if n := len(ignoredFields(c.ComparisonIgnore)); n > 0 {
		parts = append(parts, fmt.Sprintf("%d comparison rule%s", n, plural(n, "", "s")))
	}
	return listNames(parts)
}

// askLeave asks before leaving a saved request with unsaved edits (S14):
// keep editing, save then leave, or discard then leave.
func (m *Model) askLeave(d *draft, leave func(m *Model) tea.Cmd) {
	changes := m.changes(d)
	m.modal = (&choiceModal{title: d.title() + " has unsaved edits", lines: []string{"You changed " + listNames(changes) + "."},
		options: []choiceOption{
			{label: "Keep editing"},
			{label: "Save changes", meta: caseFile(d.caseRes.ID), run: func(m *Model) tea.Cmd {
				return m.saveCase(d, false, leave)
			}},
			{label: "Discard changes", consequence: lostEdits(len(changes)), destructive: true, run: func(m *Model) tea.Cmd {
				m.discard(d)
				return leave(m)
			}},
		}}).open()
}

// discard drops a saved request's edits, going back to the version on disk.
func (m *Model) discard(d *draft) {
	current := *d.caseRes
	if d.conflict != nil {
		current = *d.conflict
	}
	deleted := d.deleted
	m.loadCase(d, current)
	d.deleted = deleted
}

// lostEdits words what discarding n edits loses.
func lostEdits(n int) string {
	if n == 1 {
		return "the edit is lost"
	}
	return fmt.Sprintf("the %d edits are lost", n)
}

// countLost words what quitting without saving n edits loses.
func countLost(n int) string {
	return fmt.Sprintf("%d edit%s %s lost", n, plural(n, "", "s"), plural(n, "is", "are"))
}

// changes names what was edited in a saved request since it was loaded.
func (m *Model) changes(d *draft) []string {
	var before project.RequestDraft
	_ = json.Unmarshal([]byte(d.baseline), &before)
	return append(requestChanges(before, d.request), d.caseChanges()...)
}

// requestChanges names each part of a request that differs: "the URL",
// "query limit", "header Accept", "the body".
func requestChanges(before, after project.RequestDraft) []string {
	var out []string
	if !strings.EqualFold(before.Method, after.Method) {
		out = append(out, "the method")
	}
	if before.URL != after.URL || before.Module != after.Module {
		out = append(out, "the URL")
	}
	for _, name := range unionKeys(before.Path, after.Path) {
		if before.Path[name] != after.Path[name] {
			out = append(out, "path "+name)
		}
	}
	out = append(out, fieldChanges("query ", before.Query, after.Query)...)
	out = append(out, fieldChanges("header ", before.Headers, after.Headers)...)
	if before.Body != after.Body || before.BodyType != after.BodyType {
		out = append(out, "the body")
	}
	toFields := func(form []project.FormField) []project.RequestField {
		out := make([]project.RequestField, len(form))
		for i, f := range form {
			out[i] = project.RequestField{Name: f.Name, Value: f.Value + "\x00" + f.File}
		}
		return out
	}
	out = append(out, fieldChanges("form field ", toFields(before.Form), toFields(after.Form))...)
	for _, name := range unionKeys(before.Variables, after.Variables) {
		if before.Variables[name] != after.Variables[name] {
			out = append(out, "variable "+name)
		}
	}
	if len(out) == 0 && encodeDraft(before) != encodeDraft(after) {
		out = append(out, "request settings")
	}
	return out
}

// fieldChanges names the fields whose values differ, by name, in the order
// they first appear.
func fieldChanges(prefix string, before, after []project.RequestField) []string {
	values := func(fields []project.RequestField) map[string]string {
		out := map[string]string{}
		for _, f := range fields {
			out[f.Name] += f.Value + "\x00"
		}
		return out
	}
	a, b := values(before), values(after)
	var names []string
	for _, f := range append(slices.Clone(before), after...) {
		if !slices.Contains(names, f.Name) {
			names = append(names, f.Name)
		}
	}
	var out []string
	for _, name := range names {
		if a[name] != b[name] {
			out = append(out, prefix+name)
		}
	}
	return out
}

// unionKeys is every key of a and b, sorted.
func unionKeys(a, b map[string]string) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range []map[string]string{a, b} {
		for k := range m {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	sort.Strings(out)
	return out
}

// quit asks before losing unsaved edits (S15): keep working, save them all
// and quit, or quit and lose them. With none, q quits at once.
func (m *Model) quit() tea.Cmd {
	var dirty []*draft
	for _, d := range m.drafts {
		if d.dirty() {
			dirty = append(dirty, d)
		}
	}
	if len(dirty) == 0 {
		return tea.Quit
	}
	sort.Slice(dirty, func(i, j int) bool { return dirty[i].title() < dirty[j].title() })
	width := 0
	for _, d := range dirty {
		width = max(width, ansi.StringWidth(d.title()))
	}
	lines := []string{infoStyle.Render("Unsaved edits:")}
	edits := 0
	for _, d := range dirty {
		changes := m.changes(d)
		edits += len(changes)
		lines = append(lines, "  "+pad(d.title(), width)+"   "+quiet.Render(listNames(changes)))
	}
	saveAll := choiceOption{label: "Save all and quit", run: func(m *Model) tea.Cmd { return m.saveAll(dirty) }}
	// Saving changes what scenarios that run these requests send, so they
	// are named first, as saving one by one does.
	var shared []string
	for _, d := range dirty {
		if refs, err := project.CaseReferences(m.root, d.caseRes.ID); err == nil {
			shared = append(shared, m.scenarioNames(refs)...)
		}
	}
	if len(shared) > 0 {
		slices.Sort(shared)
		lines = append(lines, "", "Saving changes what "+listNames(slices.Compact(shared))+" send"+plural(len(slices.Compact(shared)), "s", "")+".")
	}
	m.modal = (&choiceModal{title: "Quit Reqscope?", quit: true, back: m.modal, lines: lines, options: []choiceOption{
		{label: "Keep working"},
		saveAll,
		{label: "Discard edits and quit", consequence: countLost(edits), destructive: true,
			run: func(*Model) tea.Cmd { return tea.Quit }},
	}}).open()
	return nil
}

// saveAll writes every draft, then quits. One that cannot be written, such
// as one changed on disk meanwhile, stops the quit and says why.
func (m *Model) saveAll(dirty []*draft) tea.Cmd {
	for _, d := range dirty {
		revision := d.caseRes.Revision
		if d.deleted {
			revision = ""
		}
		saved, err := m.writeDraft(d, revision)
		if err != nil {
			m.sync()
			m.fail(fmt.Errorf("could not save %s, so Reqscope is still open: %w", d.title(), err))
			return nil
		}
		m.loadCase(d, saved)
	}
	return tea.Quit
}
