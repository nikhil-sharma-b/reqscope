package tui

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

// A step sends a saved request or its own request, made from an endpoint
// and kept in the scenario (v2 06). Its own request opens in the request
// screen, and each change is saved into the scenario straight away.

// stepRef ties a request on screen to the scenario step it belongs to.
type stepRef struct {
	editor *scenarioEditor
	id     string
}

// stepRequest is what a step sends: its name and request. ok is false when
// its saved request is gone.
func (m *Model) stepRequest(st project.ScenarioStep) (name string, r project.RequestDraft, ok bool) {
	if st.Request != nil {
		return st.Name, *st.Request, true
	}
	if c, found := m.caseByID(st.CaseID); found {
		return c.Name, c.Request, true
	}
	return "missing saved request", project.RequestDraft{}, false
}

// stepWhere says what a step sends and where it is kept, in one line.
func (m *Model) stepWhere(st project.ScenarioStep) string {
	if st.Request != nil {
		return m.routeName(*st.Request) + " · kept in this scenario"
	}
	if c, ok := m.caseByID(st.CaseID); ok {
		return m.routeName(c.Request) + " · saved request " + caseFile(c.ID)
	}
	return ""
}

// stepPicker adds an endpoint or a saved request as the last step (P5):
// endpoints in path order, each with its saved requests beneath.
func (m *Model) stepPicker() {
	e := m.scen
	type entry struct {
		item pickItem
		add  func(m *Model)
	}
	var entries []entry
	byEndpoint := map[string][]project.CaseResource{}
	var loose []project.CaseResource
	for _, c := range m.data.cases {
		if _, ok := m.data.endpoints[c.Request.EndpointID]; ok {
			byEndpoint[c.Request.EndpointID] = append(byEndpoint[c.Request.EndpointID], c)
		} else {
			loose = append(loose, c)
		}
	}
	saved := func(c project.CaseResource, route string) entry {
		return entry{pickItem{label: "    " + c.Name, detail: "saved request · " + route}, func(m *Model) { m.addStep(c) }}
	}
	endpoints := make([]*project.Endpoint, 0, len(m.data.endpoints))
	for _, ep := range m.data.endpoints {
		endpoints = append(endpoints, ep)
	}
	sort.Slice(endpoints, func(i, j int) bool {
		if endpoints[i].Path != endpoints[j].Path {
			return endpoints[i].Path < endpoints[j].Path
		}
		return methodRank(endpoints[i].Method) < methodRank(endpoints[j].Method)
	})
	for _, ep := range endpoints {
		summary, _ := ep.Operation["summary"].(string)
		entries = append(entries, entry{pickItem{label: pad(ep.Method, 7) + " " + ep.Path, detail: summary, style: methodStyle(ep.Method)}, func(m *Model) { m.addEndpointStep(ep) }})
		cases := byEndpoint[ep.ID]
		sort.Slice(cases, func(i, j int) bool { return cases[i].Name < cases[j].Name })
		for _, c := range cases {
			entries = append(entries, saved(c, ep.Method+" "+ep.Path))
		}
	}
	sort.Slice(loose, func(i, j int) bool { return loose[i].Name < loose[j].Name })
	for _, c := range loose {
		entries = append(entries, saved(c, m.routeName(c.Request)))
	}
	if len(entries) == 0 {
		m.say("Import an API or save a request first: each step sends one.")
		return
	}
	where := "It runs first."
	if n := len(e.s.Steps); n > 0 {
		where = fmt.Sprintf("It runs after step %d.", n)
	}
	p := &pickerModal{title: "Add step", filter: newInput("", "type to find"), width: 84,
		note: "Pick what the step sends. " + where,
		pick: func(m *Model, i int) tea.Cmd { entries[i].add(m); return nil }}
	for _, en := range entries {
		p.items = append(p.items, en.item)
	}
	m.modal = p
}

// uniqueStepID is a step id from a name, not yet used in the scenario.
func (e *scenarioEditor) uniqueStepID(name string) string {
	taken := func(id string) bool {
		return slices.ContainsFunc(e.s.Steps, func(st project.ScenarioStep) bool { return st.ID == id })
	}
	id := stepSlug(name)
	for n := 2; taken(id); n++ {
		id = fmt.Sprintf("%s-%d", stepSlug(name), n)
	}
	return id
}

// appendStep adds a step and saves, putting things back if it can't.
func (m *Model) appendStep(st project.ScenarioStep) bool {
	e := m.scen
	e.s.Steps = append(e.s.Steps, st)
	e.cursor = len(e.s.Steps)
	if err := m.saveScenarioDraft(); err != nil {
		e.s.Steps = e.s.Steps[:len(e.s.Steps)-1]
		e.cursor = len(e.s.Steps)
		m.fail(err)
		return false
	}
	return true
}

func (m *Model) addStep(c project.CaseResource) {
	m.appendStep(project.ScenarioStep{ID: m.scen.uniqueStepID(c.Name), CaseID: c.ID})
}

// addEndpointStep adds a step with its own request, filled from the
// contract the way opening the endpoint fills it.
func (m *Model) addEndpointStep(ep *project.Endpoint) {
	r, _ := project.EndpointDraft(*ep)
	// A step sends without anyone opening it, so it starts from the
	// contract's example body, as editing an empty body does.
	if r.Body == "" && r.BodyType == "json" {
		if sample := project.BodySample(*ep); sample != nil {
			r.Body = prettyBody(exampleJSON(sample))
		}
	}
	name, _ := ep.Operation["summary"].(string)
	if strings.TrimSpace(name) == "" {
		name = ep.Method + " " + ep.Path
	}
	m.appendStep(project.ScenarioStep{ID: m.scen.uniqueStepID(name), Name: name, Request: &r})
}

// openStep is what can be done with a step: fill its fields from earlier
// steps, change what it sends, or remove it. Plain matches come first.
func (m *Model) openStep(i int) {
	st := m.scen.s.Steps[i]
	c := &choiceModal{title: m.stepTitle(i)}
	if where := m.stepWhere(st); where != "" {
		c.lines = []string{quiet.Render(where)}
	}
	if len(st.SecretExtracts) > 0 {
		c.lines = append(c.lines, "", "This step logs in and passes its token on.", quiet.Render("Sign-in does this for every request to the environment, and renews the token."))
		c.options = append(c.options, choiceOption{label: "Use sign-in instead…", run: func(m *Model) tea.Cmd { m.openSignIn(""); return nil }})
	}
	for _, s := range m.suggestValues(m.scen.s, i) {
		c.options = append(c.options, choiceOption{label: "Use " + valueWords(s.from) + " for " + s.field.words(), tag: "  suggested",
			run: func(m *Model) tea.Cmd { m.passValue(s.from, i, s.field); return nil }})
	}
	if i > 0 {
		c.options = append(c.options, choiceOption{label: "Fill a field from an earlier step…", run: func(m *Model) tea.Cmd { m.fillFromEarlier(i); return nil }})
	}
	if _, _, ok := m.stepRequest(st); ok {
		c.options = append(c.options, choiceOption{label: "Edit the request", run: func(m *Model) tea.Cmd { m.openStepRequest(i); return nil }})
	}
	if st.Request == nil {
		if _, _, ok := m.stepRequest(st); ok {
			c.options = append(c.options, choiceOption{label: "Copy the request into this scenario", tag: "  to fill any field",
				run: func(m *Model) tea.Cmd { m.copyStepRequest(i); return nil }})
		}
	}
	for _, name := range sortedKeys(st.Extracts) {
		c.options = append(c.options, choiceOption{label: "Passes " + displayPointer(st.Extracts[name]) + " as " + name,
			run: func(m *Model) tea.Cmd { m.passedMenu(i, name); return nil }})
	}
	if len(m.scen.s.Steps) > 1 {
		c.options = append(c.options, choiceOption{label: "Remove step…", run: func(m *Model) tea.Cmd { m.confirmRemoveStep(i); return nil }})
	}
	m.modal = c.open()
}

// copyStepRequest gives a saved-request step its own copy, so its fields
// can be filled without changing the saved request.
func (m *Model) copyStepRequest(i int) {
	e := m.scen
	st := e.s.Steps[i]
	c, ok := m.caseByID(st.CaseID)
	if !ok {
		return
	}
	r := project.CloneDraft(c.Request)
	previous := e.s.Steps
	e.s.Steps = slices.Clone(e.s.Steps)
	e.s.Steps[i].CaseID, e.s.Steps[i].Name, e.s.Steps[i].Request = "", c.Name, &r
	if err := m.saveScenarioDraft(); err != nil {
		e.s.Steps = previous
		m.fail(err)
		return
	}
	m.ok("Step " + fmt.Sprint(i+1) + " now has its own copy of “" + c.Name + "”")
}

// confirmRemoveStep is a Choice list with Keep selected.
func (m *Model) confirmRemoveStep(i int) {
	e := m.scen
	lines := []string{"The scenario stops sending it."}
	if len(stepSets(e.s.Steps[i])) > 0 {
		lines = append(lines, "Later steps no longer get the values it passes.")
	}
	m.modal = (&choiceModal{title: fmt.Sprintf("Remove step %d?", i+1), lines: lines, options: []choiceOption{
		{label: "Keep step"},
		{label: "Remove step", destructive: true, run: func(m *Model) tea.Cmd {
			previous := e.s.Steps
			e.s.Steps = slices.Delete(slices.Clone(e.s.Steps), i, i+1)
			if err := m.saveScenarioDraft(); err != nil {
				e.s.Steps = previous
				m.fail(err)
				return nil
			}
			e.cursor = min(i, len(e.s.Steps))
			m.ok(fmt.Sprintf("Removed step %d", i+1))
			return nil
		}},
	}}).open()
}

// openStepRequest shows a step's request in the request screen; going back
// returns to the scenario.
func (m *Model) openStepRequest(i int) {
	e := m.scen
	st := e.s.Steps[i]
	if st.Request == nil {
		c, ok := m.caseByID(st.CaseID)
		if !ok {
			return
		}
		d := m.caseDraft(c)
		d.returnTo = e
		m.scen = nil
		m.show(d)
		return
	}
	key := "step:" + e.s.ID + "/" + st.ID
	d := m.drafts[key]
	if d == nil || d.baseline != newDraft("", *st.Request).baseline {
		d = newDraft(key, project.CloneDraft(*st.Request))
		if ep, ok := m.data.endpoints[st.Request.EndpointID]; ok {
			var r project.RequestDraft
			r, d.guided = project.EndpointDraft(*ep)
			d.contractType = r.ContentType
		}
		m.drafts[key] = d
	}
	d.label, d.step, d.returnTo = st.Name, &stepRef{editor: e, id: st.ID}, e
	m.scen = nil
	m.show(d)
}

// stepEdited says whether a step's request has changes not yet in the
// scenario.
func (d *draft) stepEdited() bool {
	return d.step != nil && encodeDraft(d.request) != d.baseline
}

// keepStep saves the step request on screen into its scenario when it
// changed. Changes are kept as they are made, as in the scenario editor.
func (m *Model) keepStep() {
	d := m.req
	if d == nil || !d.stepEdited() {
		return
	}
	e := d.step.editor
	i := slices.IndexFunc(e.s.Steps, func(st project.ScenarioStep) bool { return st.ID == d.step.id })
	if i < 0 {
		m.warn("This step is no longer in the scenario, so changes aren't kept")
		return
	}
	r := project.CloneDraft(d.request)
	previous := e.s.Steps
	e.s.Steps = slices.Clone(e.s.Steps)
	e.s.Steps[i].Request = &r
	if err := m.saveScenario(e); err != nil {
		e.s.Steps = previous
		m.fail(err)
		return
	}
	d.baseline = encodeDraft(d.request)
}

// stepNumber is the step's place in its scenario, from 1.
func (d *draft) stepNumber() int {
	return slices.IndexFunc(d.step.editor.s.Steps, func(st project.ScenarioStep) bool { return st.ID == d.step.id }) + 1
}

// passedIn names the values earlier steps pass to a step's request, each
// with where it comes from: petId → step 1's id.
func (d *draft) passedIn() map[string]string {
	if d.step == nil {
		return nil
	}
	steps := d.step.editor.s.Steps
	at := d.stepNumber() - 1
	if at < 0 {
		return nil
	}
	source := func(i int, extract string) string {
		if p, ok := steps[i].Extracts[extract]; ok {
			return fmt.Sprintf("step %d's %s", i+1, displayPointer(p))
		}
		if x, ok := steps[i].SecretExtracts[extract]; ok {
			return fmt.Sprintf("step %d's %s", i+1, displayPointer(x.Pointer))
		}
		return ""
	}
	out := map[string]string{}
	for i := range at {
		for _, n := range stepSets(steps[i]) {
			if s := source(i, n); s != "" {
				out[n] = s
			}
		}
	}
	for n, b := range steps[at].Bindings {
		for i := range at {
			if steps[i].ID == b.StepID {
				if s := source(i, b.Extract); s != "" {
					out[n] = s
				}
			}
		}
	}
	return out
}

// leaveForScenario goes back to the scenario a request was opened from.
func (m *Model) leaveForScenario(d *draft) {
	e := d.returnTo
	d.returnTo = nil
	m.screen = browseScreen
	if e != nil {
		m.scen = e
	}
}
