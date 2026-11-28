package tui

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/google/uuid"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

// scenarioEditor builds a scenario from saved requests (P3–P6). Every change
// is saved straight away once the scenario has a step; values pass by name,
// and the bindings a run needs are worked out from who sets and uses them.
type scenarioEditor struct {
	s        project.Scenario
	revision string
	// cursor is a step, or len(steps) for the Add step row.
	cursor int
	// moving is the step being reordered (P4), -1 when none; before is the
	// order to go back to when the move is cancelled.
	moving int
	before []project.ScenarioStep
}

func scenarioFile(id string) string { return "scenarios/" + id + ".yaml" }

// newScenario names a scenario, then opens its editor on the step picker.
func (m *Model) newScenario() {
	if m.busy != nil {
		m.say("Wait for the running request, or press esc to cancel it")
		return
	}
	m.modal = &promptModal{title: "New scenario", label: "create", input: newInput("", "Name"),
		note: []string{"A scenario runs saved requests in order and passes values between them."},
		submit: func(m *Model, name string) (tea.Cmd, error) {
			name = strings.TrimSpace(name)
			if name == "" {
				return nil, project.Fail("invalid_input", "name the scenario")
			}
			m.scen = &scenarioEditor{s: project.Scenario{ID: uuid.NewString(), Name: name, Steps: []project.ScenarioStep{}}, moving: -1}
			m.modal = nil
			m.stepPicker()
			return nil, nil
		}}
}

// openScenarioEditor edits a saved scenario's steps.
func (m *Model) openScenarioEditor(s project.ScenarioResource) {
	current, err := project.GetScenario(m.root, s.ID)
	if err != nil {
		m.fail(err)
		return
	}
	sc := current.Scenario
	sc.Steps = slices.Clone(sc.Steps)
	m.scen = &scenarioEditor{s: sc, revision: current.Revision, moving: -1}
}

func (m *Model) caseByID(id string) (project.CaseResource, bool) {
	for _, c := range m.data.cases {
		if c.ID == id {
			return c, true
		}
	}
	return project.CaseResource{}, false
}

var templateName = regexp.MustCompile(`\{\{\s*([^{}]+?)\s*\}\}`)

// templateNames lists the {{name}} values a saved request writes anywhere.
func templateNames(d project.RequestDraft) []string {
	d.Variables = nil
	b, _ := json.Marshal(d)
	seen := map[string]bool{}
	var out []string
	for _, match := range templateName.FindAllStringSubmatch(string(b), -1) {
		name := match[1]
		if strings.HasPrefix(name, "secret:") || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

func stepSets(st project.ScenarioStep) []string {
	var out []string
	for n := range st.Extracts {
		out = append(out, n)
	}
	for n := range st.SecretExtracts {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// normalizeSteps rebinds every {{name}} a step writes to the nearest earlier
// step that sets it. A binding made by hand under another name stays while
// its producer is still earlier.
func (m *Model) normalizeSteps(steps []project.ScenarioStep) []project.ScenarioStep {
	out := slices.Clone(steps)
	for i := range out {
		st := out[i]
		bindings := map[string]project.ScenarioBinding{}
		var names []string
		if c, ok := m.caseByID(st.CaseID); ok {
			names = templateNames(c.Request)
		}
		earlier := func(stepID, extract string) bool {
			for j := 0; j < i; j++ {
				if out[j].ID == stepID && slices.Contains(stepSets(out[j]), extract) {
					return true
				}
			}
			return false
		}
		for name, b := range st.Bindings {
			if (name != b.Extract || !slices.Contains(names, name)) && earlier(b.StepID, b.Extract) {
				bindings[name] = b
			}
		}
		for _, name := range names {
			if _, ok := bindings[name]; ok {
				continue
			}
			for j := i - 1; j >= 0; j-- {
				if slices.Contains(stepSets(out[j]), name) {
					bindings[name] = project.ScenarioBinding{StepID: out[j].ID, Extract: name}
					break
				}
			}
		}
		if len(bindings) == 0 {
			bindings = nil
		}
		st.Bindings = bindings
		out[i] = st
	}
	return out
}

// stepUse is one value a step uses, and whether an earlier step sets it.
type stepUse struct {
	name     string
	resolved bool
}

// stepUses lists the values a step uses: {{name}}s some step in the
// scenario sets, and names bound by hand.
func (m *Model) stepUses(steps []project.ScenarioStep, i int) []stepUse {
	set := map[string]bool{}
	for _, st := range steps {
		for _, n := range stepSets(st) {
			set[n] = true
		}
	}
	used := map[string]bool{}
	if c, ok := m.caseByID(steps[i].CaseID); ok {
		for _, n := range templateNames(c.Request) {
			if set[n] {
				used[n] = true
			}
		}
	}
	for n := range steps[i].Bindings {
		used[n] = true
	}
	var out []stepUse
	for _, n := range sortedKeys(used) {
		_, bound := steps[i].Bindings[n]
		out = append(out, stepUse{name: n, resolved: bound})
	}
	return out
}

func displayPointer(p string) string {
	if p == "" {
		return "$"
	}
	var b strings.Builder
	b.WriteString("$")
	for _, seg := range strings.Split(strings.TrimPrefix(p, "/"), "/") {
		seg = strings.NewReplacer("~1", "/", "~0", "~").Replace(seg)
		if strings.ContainsAny(seg, ".[] ") {
			return p
		}
		if _, err := strconv.Atoi(seg); err == nil {
			b.WriteString("[" + seg + "]")
		} else {
			b.WriteString("." + seg)
		}
	}
	return b.String()
}

// toPointer reads $.a.b[0] or a JSON Pointer such as /a/b/0.
func toPointer(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "$") {
		return s
	}
	s = strings.NewReplacer("[", ".", "]", "").Replace(strings.TrimPrefix(s, "$"))
	var segs []string
	for _, seg := range strings.Split(s, ".") {
		if seg != "" {
			segs = append(segs, strings.NewReplacer("~", "~0", "/", "~1").Replace(seg))
		}
	}
	if len(segs) == 0 {
		return ""
	}
	return "/" + strings.Join(segs, "/")
}

// saveScenarioDraft writes the scenario once it has a step.
func (m *Model) saveScenarioDraft() error {
	e := m.scen
	e.s.Steps = m.normalizeSteps(e.s.Steps)
	if len(e.s.Steps) == 0 {
		return nil
	}
	saved, err := project.SaveScenario(m.root, e.s, e.revision, false)
	if err != nil {
		return err
	}
	e.revision = saved.Revision
	m.sync()
	m.selectScenario(saved.ID)
	m.ok("Saved")
	return nil
}

func (m *Model) selectScenario(id string) {
	for i, item := range m.filteredScenarios() {
		if item.ID == id {
			m.lists[scenariosTab].cursor = i
		}
	}
}

func (m *Model) closeScenarioEditor() {
	e := m.scen
	m.scen = nil
	if e != nil && e.revision == "" {
		m.say("Nothing saved: a scenario needs a step")
	}
}

func (e *scenarioEditor) update(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	n := len(e.s.Steps)
	if e.moving >= 0 {
		switch key {
		case "up", "k", "alt+up":
			e.move(-1)
		case "down", "j", "alt+down":
			e.move(1)
		case "enter":
			e.moving, e.before = -1, nil
			if err := m.saveScenarioDraft(); err != nil {
				m.fail(err)
			}
		case "esc":
			e.s.Steps, e.cursor = e.before, slices.IndexFunc(e.before, func(st project.ScenarioStep) bool { return st.ID == e.s.Steps[e.moving].ID })
			e.moving, e.before = -1, nil
		}
		return nil
	}
	switch key {
	case "esc":
		m.closeScenarioEditor()
		return nil
	case "enter":
		if e.cursor >= n {
			m.stepPicker()
		} else {
			m.openStep(e.cursor)
		}
		return nil
	case "alt+up", "alt+down":
		if e.cursor < n && n > 1 {
			e.moving, e.before = e.cursor, slices.Clone(e.s.Steps)
			if key == "alt+up" {
				e.move(-1)
			} else {
				e.move(1)
			}
		}
		return nil
	}
	id, ok := m.keys.resolve(contexts["steps"], key)
	if !ok {
		if msg.Text != "" {
			m.say(key + " does nothing here. Press " + m.keyName(actHelp) + " to see the keys.")
		}
		return nil
	}
	switch id {
	case actUp:
		e.cursor = max(0, e.cursor-1)
	case actDown:
		e.cursor = min(n, e.cursor+1)
	case actTop:
		e.cursor = 0
	case actBottom:
		e.cursor = n
	case actPalette:
		m.modal = m.scenarioEditorMenu()
	case actTab1, actTab3, actTab4:
		m.closeScenarioEditor()
		return m.do(id)
	default:
		return m.do(id)
	}
	return nil
}

func (e *scenarioEditor) move(by int) {
	to := e.moving + by
	if to < 0 || to >= len(e.s.Steps) {
		return
	}
	e.s.Steps[e.moving], e.s.Steps[to] = e.s.Steps[to], e.s.Steps[e.moving]
	e.moving, e.cursor = to, to
}

// stepPicker adds a saved request as the last step (P5), grouped by endpoint.
func (m *Model) stepPicker() {
	e := m.scen
	if len(m.data.cases) == 0 {
		m.say("Save a request first. Only saved requests can be steps.")
		return
	}
	cases := slices.Clone(m.data.cases)
	route := func(c project.CaseResource) string {
		method, path := m.caseRoute(c.Request)
		return method + " " + path
	}
	sort.SliceStable(cases, func(i, j int) bool {
		if a, b := route(cases[i]), route(cases[j]); a != b {
			return a < b
		}
		return cases[i].Name < cases[j].Name
	})
	where := "It runs first."
	if n := len(e.s.Steps); n > 0 {
		where = fmt.Sprintf("It runs after step %d.", n)
	}
	c := &choiceModal{title: "Add step", lines: []string{"Pick a saved request. " + where},
		below:      []string{quiet.Render("Only saved requests can be steps. Save one from a request with " + m.keyName(actPalette) + ".")},
		enterLabel: "add"}
	for i, cs := range cases {
		c.options = append(c.options, choiceOption{label: cs.Name, meta: route(cs), gap: i > 0 && route(cases[i-1]) != route(cs),
			run: func(m *Model) tea.Cmd { m.addStep(cs); return nil }})
	}
	m.modal = c.open()
}

func stepSlug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteRune('-')
			dash = true
		}
	}
	if s := strings.Trim(b.String(), "-"); s != "" {
		return s
	}
	return "step"
}

func (m *Model) addStep(c project.CaseResource) {
	e := m.scen
	id := stepSlug(c.Name)
	taken := func(id string) bool {
		return slices.ContainsFunc(e.s.Steps, func(st project.ScenarioStep) bool { return st.ID == id })
	}
	for n := 2; taken(id); n++ {
		id = fmt.Sprintf("%s-%d", stepSlug(c.Name), n)
	}
	e.s.Steps = append(e.s.Steps, project.ScenarioStep{ID: id, CaseID: c.ID})
	e.cursor = len(e.s.Steps)
	if err := m.saveScenarioDraft(); err != nil {
		e.s.Steps = e.s.Steps[:len(e.s.Steps)-1]
		m.fail(err)
	}
}

func (m *Model) stepTitle(i int) string {
	st := m.scen.s.Steps[i]
	name := "missing saved request"
	if c, ok := m.caseByID(st.CaseID); ok {
		name = c.Name
	}
	return fmt.Sprintf("Step %d · %s", i+1, name)
}

// openStep goes straight to passing a value when the step passes none yet.
func (m *Model) openStep(i int) {
	st := m.scen.s.Steps[i]
	if len(st.Extracts) == 0 {
		m.valueForm(i, "")
		return
	}
	c := &choiceModal{title: m.stepTitle(i)}
	if cs, ok := m.caseByID(st.CaseID); ok {
		c.lines = []string{quiet.Render(m.routeName(cs.Request) + " · " + caseFile(cs.ID))}
	}
	for _, name := range sortedKeys(st.Extracts) {
		c.options = append(c.options, choiceOption{label: name + " ← " + displayPointer(st.Extracts[name]), tag: "  passed to later steps",
			run: func(m *Model) tea.Cmd { m.valueForm(i, name); return nil }})
	}
	c.options = append(c.options,
		choiceOption{label: "Pass another value…", run: func(m *Model) tea.Cmd { m.valueForm(i, ""); return nil }},
		choiceOption{label: "Remove step " + strconv.Itoa(i+1), consequence: "later steps stop getting its values", destructive: true, gap: true,
			run: func(m *Model) tea.Cmd { m.confirmRemoveStep(i); return nil }})
	m.modal = c.open()
}

// valueForm passes a value from the step's response to later steps (P6).
func (m *Model) valueForm(i int, name string) {
	st := m.scen.s.Steps[i]
	from := ""
	if name != "" {
		from = displayPointer(st.Extracts[name])
	}
	note := []string{}
	if cs, ok := m.caseByID(st.CaseID); ok {
		note = append(note, quiet.Render(m.routeName(cs.Request)+" · "+caseFile(cs.ID)), "")
	}
	note = append(note, section("Pass to later steps"), quiet.Render("Later steps write {{name}} in a path, query, header or body."))
	m.modal = &formModal{title: m.stepTitle(i), label: "save", note: note,
		fields: []*formField{
			{label: "Name", input: newInput(name, "petId")},
			{label: "From", input: newInput(from, "$.id"), note: "response body"},
		},
		submit: func(m *Model, f *formModal) (tea.Cmd, error) {
			next := strings.TrimSpace(f.fields[0].value())
			if next == "" || strings.ContainsAny(next, "{} ") {
				return nil, project.Fail("invalid_input", "name the value without spaces or braces")
			}
			pointer := toPointer(f.fields[1].value())
			if _, ok := st.SecretExtracts[next]; ok {
				return nil, project.Fail("invalid_input", "%s is already a protected value of this step", next)
			}
			e := m.scen
			steps := slices.Clone(e.s.Steps)
			extracts := map[string]string{}
			for k, v := range steps[i].Extracts {
				if k != name {
					extracts[k] = v
				}
			}
			extracts[next] = pointer
			steps[i].Extracts = extracts
			previous := e.s.Steps
			e.s.Steps = steps
			if err := project.ValidateScenario(project.Scenario{ID: e.s.ID, Name: e.s.Name, Steps: m.normalizeSteps(steps)}); err != nil {
				e.s.Steps = previous
				return nil, err
			}
			if err := m.saveScenarioDraft(); err != nil {
				e.s.Steps = previous
				return nil, err
			}
			m.modal = nil
			return nil, nil
		}}
}

// confirmRemoveStep is a Choice list with Keep selected.
func (m *Model) confirmRemoveStep(i int) {
	title := m.stepTitle(i)
	m.modal = (&choiceModal{title: "Remove " + strings.ToLower(title[:1]) + title[1:] + "?",
		lines: []string{"Its saved request stays. Later steps stop getting its values."},
		options: []choiceOption{
			{label: "Keep step " + strconv.Itoa(i+1)},
			{label: "Remove step " + strconv.Itoa(i+1), consequence: "later steps stop getting its values", destructive: true,
				run: func(m *Model) tea.Cmd { m.removeStep(i); return nil }},
		}}).open()
}

func (m *Model) removeStep(i int) {
	e := m.scen
	if len(e.s.Steps) == 1 && e.revision != "" {
		m.say("A scenario needs a step. Delete the scenario from the " + m.keyName(actPalette) + " menu instead.")
		return
	}
	previous := e.s.Steps
	e.s.Steps = slices.Delete(slices.Clone(previous), i, i+1)
	e.cursor = min(e.cursor, len(e.s.Steps))
	if err := m.saveScenarioDraft(); err != nil {
		e.s.Steps = previous
		m.fail(err)
	}
}

// scenarioEditorMenu is the : menu in the editor.
func (m *Model) scenarioEditorMenu() modal {
	e := m.scen
	c := &choiceModal{title: e.s.Name, other: searchCommands, lines: []string{quiet.Render(m.scenarioSubtitle(e.s, e.revision != ""))}}
	if e.revision != "" {
		c.options = append(c.options, choiceOption{label: "Run", meta: displayKey(m.keys.key(actRunScenario)), run: func(m *Model) tea.Cmd {
			return m.runScenarioByID(e.s.ID)
		}})
	}
	c.options = append(c.options,
		choiceOption{label: "Add step…", run: func(m *Model) tea.Cmd { m.stepPicker(); return nil }},
		choiceOption{label: "Check", run: func(m *Model) tea.Cmd { m.checkScenario(e.s, true); return nil }},
		choiceOption{label: "Rename…", run: func(m *Model) tea.Cmd { m.renameScenario(); return nil }})
	if e.revision != "" {
		c.options = append(c.options, choiceOption{label: "Edit as YAML…", run: func(m *Model) tea.Cmd {
			m.scen = nil
			return m.writeScenario(e.s, e.revision)
		}})
	}
	if e.cursor < len(e.s.Steps) {
		i := e.cursor
		c.options = append(c.options, choiceOption{label: "Remove step " + strconv.Itoa(i+1), consequence: "later steps stop getting its values", destructive: true,
			run: func(m *Model) tea.Cmd { m.confirmRemoveStep(i); return nil }})
	}
	if s, ok := m.scenarioByID(e.s.ID); ok {
		c.options = append(c.options, choiceOption{label: "Delete…", run: func(m *Model) tea.Cmd { m.confirmDeleteScenario(s); return nil }})
	}
	c.options = append(c.options, allCommands())
	return c.open()
}

func (m *Model) renameScenario() {
	e := m.scen
	m.modal = &promptModal{title: "Rename the scenario", label: "rename", input: newInput(e.s.Name, "Name"),
		submit: func(m *Model, name string) (tea.Cmd, error) {
			name = strings.TrimSpace(name)
			if name == "" {
				return nil, project.Fail("invalid_input", "name the scenario")
			}
			previous := e.s.Name
			e.s.Name = name
			if err := m.saveScenarioDraft(); err != nil {
				e.s.Name = previous
				return nil, err
			}
			return nil, nil
		}}
}

func (m *Model) scenarioByID(id string) (project.ScenarioResource, bool) {
	for _, s := range m.data.scenarios {
		if s.ID == id {
			return s, true
		}
	}
	return project.ScenarioResource{}, false
}

func (m *Model) runScenarioByID(id string) tea.Cmd {
	s, ok := m.scenarioByID(id)
	if !ok {
		m.say("Add a step first")
		return nil
	}
	m.scen = nil
	m.switchTab(scenariosTab)
	m.selectScenario(id)
	return m.runScenario(s)
}

func (m *Model) scenarioSubtitle(s project.Scenario, saved bool) string {
	steps := fmt.Sprintf("%d step%s", len(s.Steps), plural(len(s.Steps), "", "s"))
	if !saved {
		return "Not saved yet · add a step"
	}
	return scenarioFile(s.ID) + " · " + steps
}

// scenarioMenu is the : menu on a scenario's row (P7).
func (m *Model) scenarioMenu(s project.ScenarioResource) modal {
	c := &choiceModal{title: s.Name, other: searchCommands,
		lines: []string{quiet.Render(m.scenarioSubtitle(s.Scenario, true))},
		options: []choiceOption{
			{label: "Run", meta: displayKey(m.keys.key(actRunScenario)), run: func(m *Model) tea.Cmd { return m.runScenario(s) }},
			{label: "Edit steps…", meta: strconv.Itoa(len(s.Steps)), run: func(m *Model) tea.Cmd { m.openScenarioEditor(s); return nil }},
			{label: "Check", run: func(m *Model) tea.Cmd { m.checkScenario(s.Scenario, false); return nil }},
			{label: "Approve protected logins…", run: func(m *Model) tea.Cmd { m.approveLogins(s); return nil }},
			{label: "Duplicate", run: func(m *Model) tea.Cmd { m.duplicateScenario(s); return nil }},
			{label: "Delete…", run: func(m *Model) tea.Cmd { m.confirmDeleteScenario(s); return nil }},
			allCommands(),
		}}
	if !slices.ContainsFunc(s.Steps, func(st project.ScenarioStep) bool { return len(st.SecretExtracts) > 0 }) {
		c.options = slices.DeleteFunc(c.options, func(o choiceOption) bool { return o.label == "Approve protected logins…" })
	}
	return c.open()
}

func (m *Model) duplicateScenario(s project.ScenarioResource) {
	dup := s.Scenario
	dup.ID, dup.Name = uuid.NewString(), s.Name+" copy"
	saved, err := project.SaveScenario(m.root, dup, "", false)
	if err != nil {
		m.fail(err)
		return
	}
	m.sync()
	m.selectScenario(saved.ID)
	m.ok("Duplicated as “" + dup.Name + "”")
}

// confirmDeleteScenario is a Choice list with Keep selected.
func (m *Model) confirmDeleteScenario(s project.ScenarioResource) {
	m.modal = (&choiceModal{title: "Delete “" + s.Name + "”?",
		lines: []string{"This removes:", "  " + scenarioFile(s.ID), "Its saved requests stay. History keeps its past runs."},
		options: []choiceOption{
			{label: "Keep " + s.Name},
			{label: "Delete " + s.Name, consequence: "can't be undone", destructive: true, run: func(m *Model) tea.Cmd {
				revision := s.Revision
				if m.scen != nil && m.scen.s.ID == s.ID {
					revision = m.scen.revision
				}
				if _, err := project.DeleteScenario(m.root, s.ID, revision, false); err != nil {
					m.fail(err)
					return nil
				}
				if m.scen != nil && m.scen.s.ID == s.ID {
					m.scen = nil
				}
				m.sync()
				m.ok("Deleted “" + s.Name + "”")
				return nil
			}},
		}}).open()
}

// scenarioProblem is one thing that stops a scenario running.
type scenarioProblem struct {
	text, fix string
	warn      bool
	step      int
	approve   bool
}

// scenarioProblems are values used before they are set, missing saved
// requests and protected logins not approved in the active environment.
func (m *Model) scenarioProblems(s project.Scenario, saved bool) []scenarioProblem {
	steps := m.normalizeSteps(s.Steps)
	var out []scenarioProblem
	for i, st := range steps {
		if _, ok := m.caseByID(st.CaseID); !ok {
			out = append(out, scenarioProblem{text: fmt.Sprintf("Step %d's saved request is missing", i+1), fix: "Remove the step, or restore the saved request.", step: i})
			continue
		}
		for _, u := range m.stepUses(steps, i) {
			if u.resolved {
				continue
			}
			fix := "Set it in an earlier step."
			for j := i + 1; j < len(steps); j++ {
				if slices.Contains(stepSets(steps[j]), u.name) {
					fix = fmt.Sprintf("Move step %d below step %d, or set it in an earlier step.", i+1, j+1)
					break
				}
			}
			out = append(out, scenarioProblem{text: fmt.Sprintf("Step %d uses %s, but no earlier step sets it", i+1, u.name), fix: fix, step: i})
		}
	}
	login := slices.IndexFunc(steps, func(st project.ScenarioStep) bool { return len(st.SecretExtracts) > 0 })
	if login < 0 || !saved {
		return out
	}
	if m.data.activeEnv == "" {
		return append(out, scenarioProblem{text: fmt.Sprintf("Step %d logs in; choose an environment to check its approval", login+1), warn: true, step: login})
	}
	approved, err := project.ScenarioLoginsApproved(m.root, m.data.activeEnv, s.ID)
	if err != nil {
		return append(out, scenarioProblem{text: sentence(err.Error()), step: login})
	}
	if !approved {
		fix := ""
		if c, ok := m.caseByID(steps[login].CaseID); ok {
			fix = m.routeName(c.Request) + " keeps a protected value for later steps."
		}
		out = append(out, scenarioProblem{text: fmt.Sprintf("Step %d logs in to %s and needs approval", login+1, m.envName(m.data.activeEnv)), fix: fix, warn: true, step: login, approve: true})
	}
	return out
}

// checkScenario says the scenario is ready to run (P8) or lists what blocks
// it (P9).
func (m *Model) checkScenario(s project.Scenario, inEditor bool) {
	saved := true
	if inEditor {
		saved = m.scen.revision != ""
	}
	if saved {
		if _, err := project.CheckScenario(m.root, s.ID); err != nil {
			m.fail(err)
			return
		}
	}
	problems := m.scenarioProblems(s, saved)
	back := choiceOption{label: "Back to steps", run: func(m *Model) tea.Cmd {
		if m.scen == nil {
			if r, ok := m.scenarioByID(s.ID); ok {
				m.openScenarioEditor(r)
			}
		}
		return nil
	}}
	if len(problems) == 0 {
		note := "Every value is set before it is used. No approvals needed."
		if slices.ContainsFunc(s.Steps, func(st project.ScenarioStep) bool { return len(st.SecretExtracts) > 0 }) {
			note = "Every value is set before it is used. Protected logins are approved."
		}
		c := &choiceModal{title: "Check", lines: []string{okStyle.Render("✓ " + s.Name + " is ready to run"), quiet.Render(note)}}
		if saved {
			c.options = append(c.options, choiceOption{label: "Run now", run: func(m *Model) tea.Cmd { return m.runScenarioByID(s.ID) }})
		}
		c.options = append(c.options, back)
		c.escLabel = "back"
		m.modal = c.open()
		return
	}
	lines := []string{bold.Render(s.Name + " can't run yet"), quiet.Render(fmt.Sprintf("%d problem%s", len(problems), plural(len(problems), "", "s"))), ""}
	var options []choiceOption
	goTo := -1
	for _, p := range problems {
		mark := badStyle.Render("✕ ")
		if p.warn {
			mark = warnStyle.Render("▲ ")
		}
		lines = append(lines, mark+p.text)
		if p.fix != "" {
			lines = append(lines, quiet.Render("  "+p.fix))
		}
		if p.approve {
			options = append(options, choiceOption{label: fmt.Sprintf("Approve step %d…", p.step+1), run: func(m *Model) tea.Cmd {
				if r, ok := m.scenarioByID(s.ID); ok {
					m.approveLogins(r)
				}
				return nil
			}})
		} else if goTo < 0 {
			goTo = p.step
		}
	}
	if goTo >= 0 {
		step := goTo
		options = append([]choiceOption{{label: fmt.Sprintf("Go to step %d", step+1), run: func(m *Model) tea.Cmd {
			if m.scen == nil {
				if r, ok := m.scenarioByID(s.ID); ok {
					m.openScenarioEditor(r)
				}
			}
			if m.scen != nil {
				m.scen.cursor = step
			}
			return nil
		}}}, options...)
	}
	options = append(options, back)
	m.modal = (&choiceModal{title: "Check", lines: lines, options: options, escLabel: "back"}).open()
}

// scenarioEditorView draws the editor (P3) and the move (P4).
func (m *Model) scenarioEditorView(width, height int) []string {
	e := m.scen
	w := width - 4
	steps := e.s.Steps
	lines := []string{"", bold.Render(clip(e.s.Name, w))}
	if e.moving >= 0 {
		from := slices.IndexFunc(e.before, func(st project.ScenarioStep) bool { return st.ID == steps[e.moving].ID })
		title := m.stepTitle(e.moving)
		title = fmt.Sprintf("step %d%s", from+1, title[strings.Index(title, " ·"):])
		lines = append(lines, quiet.Render(clip("Moving "+title, w)))
	} else {
		lines = append(lines, quiet.Render(clip(m.scenarioSubtitle(e.s, e.revision != ""), w)))
	}
	lines = append(lines, "", section("Steps"))
	normalized := m.normalizeSteps(steps)
	if e.moving >= 0 {
		if warning := m.moveWarning(normalized); warning != "" {
			lines = append(lines, warnStyle.Render(clip(warning, w)))
		}
	}
	pathW, nameW := 24, 26
	if w < 110 {
		pathW, nameW = max(12, w/5), max(12, w/5)
	}
	for i, st := range normalized {
		method, path, name := "", "", "missing saved request"
		if c, ok := m.caseByID(st.CaseID); ok {
			method, path = m.caseRoute(c.Request)
			path, _, _ = strings.Cut(path, "?")
			name = c.Name
		}
		gutter := "  "
		selected := i == e.cursor
		if selected {
			gutter = "▌ "
		}
		if i == e.moving {
			gutter = "≡ "
		}
		spans := []span{sp(gutter, accent), sp(fmt.Sprintf("%2d  ", i+1), quiet), sp(pad(method, 8), methodStyle(method)),
			sp(pad(clip(path, pathW-1), pathW), bold), plain(pad(clip(name, nameW-1), nameW))}
		var notes []span
		for _, n := range stepSets(st) {
			from := ""
			if p, ok := st.Extracts[n]; ok {
				from = " ← " + displayPointer(p)
			} else if x, ok := st.SecretExtracts[n]; ok {
				from = " ← " + displayPointer(x.Pointer) + " (protected)"
			}
			notes = append(notes, sp("sets  ", accent), plain(n+from+"  "))
		}
		for _, u := range m.stepUses(normalized, i) {
			text, style := u.name, lipglossPlain
			if e.moving >= 0 && u.resolved {
				text += " ✓"
			}
			if !u.resolved {
				text, style = u.name+" ✕", warnStyle
			}
			notes = append(notes, sp("uses  ", accent), sp(text+"  ", style))
		}
		lines = append(lines, row(append(spans, notes...), w, selected || i == e.moving))
	}
	add := "  "
	if e.cursor >= len(steps) && e.moving < 0 {
		add = "▌ "
	}
	lines = append(lines, row([]span{sp(add, accent), plain("    "), sp("Add step…", quiet)}, w, e.cursor >= len(steps) && e.moving < 0))
	if values := m.valueLines(normalized, w); len(values) > 0 {
		lines = append(lines, "", section("Values passed between steps"))
		lines = append(lines, values...)
	}
	lines = append(lines, "", quiet.Render(clip("Steps run top to bottom. A value can only be used after the step that sets it.", w)))
	for i := range lines {
		lines[i] = "  " + lines[i]
	}
	return block(lines, width, height)
}

// moveWarning says which value a move would leave used before it is set.
func (m *Model) moveWarning(steps []project.ScenarioStep) string {
	e := m.scen
	for _, u := range m.stepUses(steps, e.moving) {
		if !u.resolved {
			return "Here it would use " + u.name + " before it is set."
		}
	}
	for i := range steps {
		for _, u := range m.stepUses(steps, i) {
			if !u.resolved {
				return fmt.Sprintf("Here step %d would use %s before it is set.", i+1, u.name)
			}
		}
	}
	return ""
}

// valueLines say who sets and who uses each value.
func (m *Model) valueLines(steps []project.ScenarioStep, width int) []string {
	type value struct {
		set  []string
		used []string
	}
	values := map[string]*value{}
	for i, st := range steps {
		for _, n := range stepSets(st) {
			if values[n] == nil {
				values[n] = &value{}
			}
			from := ""
			if p, ok := st.Extracts[n]; ok {
				from = " from " + displayPointer(p)
			} else if x, ok := st.SecretExtracts[n]; ok {
				from = " from " + displayPointer(x.Pointer)
			}
			values[n].set = append(values[n].set, fmt.Sprintf("step %d%s", i+1, from))
		}
	}
	for i := range steps {
		for _, u := range m.stepUses(steps, i) {
			if v := values[u.name]; v != nil {
				v.used = append(v.used, strconv.Itoa(i+1))
			}
		}
	}
	var out []string
	for _, n := range sortedKeys(values) {
		v := values[n]
		text := "set by " + strings.Join(v.set, ", ")
		if len(v.used) > 0 {
			text += " · used by " + strings.Join(v.used, ", ")
		} else {
			text += " · not used yet"
		}
		out = append(out, clip(pad(n, 16)+quiet.Render(text), width))
	}
	return out
}

func (m *Model) scenarioEditorHints() []string {
	if m.scen.moving >= 0 {
		return []string{m.hint("enter", "place step", hintPrimary), m.hint("↑↓", "move", hintPlain), m.hint("esc", "cancel", hintPlain)}
	}
	enter := "edit step"
	if m.scen.cursor >= len(m.scen.s.Steps) {
		enter = "add step"
	}
	return []string{m.hint("enter", enter, hintPrimary), m.hint("alt ↑↓", "reorder", hintPlain),
		m.hint(m.keyName(actPalette), "actions", hintPlain), m.hint("esc", "back", hintPlain)}
}

// scenarioResult is a row's last run: passed, the failed step, or not run.
func (m *Model) scenarioResult(s project.ScenarioResource) span {
	r, ok := m.data.scenarioRuns[s.ID]
	if !ok {
		return sp("not run", quiet)
	}
	when := " · " + ago(r.StartedAt, time.Now())
	if r.Scenario != nil && r.Scenario.Successful {
		return sp("✓ passed"+when, okStyle)
	}
	if r.Scenario != nil {
		for i, st := range r.Scenario.Steps {
			if st.Outcome == "failed" {
				return sp(fmt.Sprintf("✕ step %d failed%s", i+1, when), badStyle)
			}
		}
	}
	return sp("✕ failed"+when, badStyle)
}

// scenarioStepLines are the preview's steps: method, path and name.
func (m *Model) scenarioStepLines(s project.Scenario, width int) []string {
	var lines []string
	pathW := min(24, max(12, width/3))
	for i, st := range s.Steps {
		method, path, name := "", "", "missing saved request"
		if c, ok := m.caseByID(st.CaseID); ok {
			method, path = m.caseRoute(c.Request)
			path, _, _ = strings.Cut(path, "?")
			name = c.Name
		}
		lines = append(lines, row([]span{sp(fmt.Sprintf("  %2d  ", i+1), quiet), sp(pad(method, 8), methodStyle(method)),
			plain(pad(clip(path, pathW-1), pathW)), plain(name)}, width, false))
	}
	return lines
}
