package tui

import (
	"slices"

	tea "charm.land/bubbletea/v2"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

// authEntry is the auth a request sends and what else it could choose, as
// last read for one environment.
type authEntry struct {
	auth    project.RequestAuth
	choices []string
	err     error
}

// authLabel is an auth choice in a few words.
func authLabel(use string) string {
	switch use {
	case "", project.AuthNone:
		return "no auth"
	case project.AuthSignIn:
		return "sign-in"
	}
	return project.RequestAuth{Use: use}.Credential()
}

// authChoiceName is an auth choice as a picker lists it.
func authChoiceName(use string) string {
	switch use {
	case project.AuthNone:
		return "No auth"
	case project.AuthSignIn:
		return "Sign-in"
	}
	return authLabel(use)
}

// draftEndpoint is the contract operation a draft sends to, and its method
// and path as people read them.
func (m *Model) draftEndpoint(d *draft) (*project.Endpoint, string, bool) {
	ep, ok := m.data.endpoints[d.request.EndpointID]
	if !ok {
		return nil, "", false
	}
	return ep, ep.Method + " " + ep.Path, true
}

// draftModule is the API a draft sends to.
func (m *Model) draftModule(d *draft) string {
	if ep, _, ok := m.draftEndpoint(d); ok {
		return ep.ModuleID
	}
	return d.request.Module
}

// cachedAuth reads an auth once per key until forgetAuth.
func (m *Model) cachedAuth(key string, read func() authEntry) authEntry {
	if a, ok := m.auths[key]; ok {
		return a
	}
	a := read()
	if m.auths == nil {
		m.auths = map[string]authEntry{}
	}
	m.auths[key] = a
	return a
}

// requestAuth is the auth the draft sends in the active environment.
func (m *Model) requestAuth(d *draft) authEntry {
	env := m.data.activeEnv
	if env == "" || m.root == "" {
		return authEntry{}
	}
	module := m.draftModule(d)
	return m.cachedAuth(env+"\x00"+d.request.EndpointID+"\x00"+module+"\x00"+d.request.Auth, func() authEntry {
		probe := d.request
		probe.Module = module
		var a authEntry
		a.auth, a.err = project.AuthFor(m.root, env, probe)
		if a.err == nil {
			a.choices, a.err = project.AuthChoices(m.root, env, module)
		}
		return a
	})
}

// envAuthEntry is what requests to module send in e when they inherit, and
// what e could send instead.
func (m *Model) envAuthEntry(e project.Resource, module string) authEntry {
	return m.cachedAuth("env\x00"+e.ID+"\x00"+module, func() authEntry {
		var a authEntry
		a.auth, a.err = project.AuthFor(m.root, e.ID, project.RequestDraft{Module: module})
		if a.err != nil {
			a.auth.Use = project.AuthNone
			return a
		}
		a.choices, a.err = project.AuthChoices(m.root, e.ID, module)
		return a
	})
}

// envAuth is what requests to module send in e when they inherit.
func (m *Model) envAuth(e project.Resource, module string) string {
	return m.envAuthEntry(e, module).auth.Use
}

// setEnvAuth makes use the auth for every request to module in e.
func (m *Model) setEnvAuth(e project.Resource, module, use, done string) tea.Cmd {
	if err := project.SetEnvironmentAuth(m.root, e.ID, module, use); err != nil {
		m.fail(err)
		return nil
	}
	m.forgetAuth()
	m.sync()
	if done != "" {
		m.ok(done)
	}
	return nil
}

// settleDefault follows a new sign-in or credential for module in e. The
// first auth in an environment becomes the auth for every request, saying
// done; after that it asks, keeping what the environment sends.
func (m *Model) settleDefault(e project.Resource, module, use, before, done string) {
	if before == use {
		return
	}
	m.forgetAuth()
	name := authLabel(use)
	others := slices.DeleteFunc(m.envAuthEntry(e, module).choices, func(c string) bool { return c == use })
	if before == project.AuthNone && len(others) == 0 {
		m.setEnvAuth(e, module, use, done)
		return
	}
	keep := func(m *Model) tea.Cmd {
		return m.setEnvAuth(e, module, before, "Requests to "+e.Name+" still send "+authLabel(before))
	}
	m.modal = (&choiceModal{title: "Send " + name + " with every request?", back: m.modal, cancel: keep,
		lines: []string{"Requests to " + m.moduleName(module) + " in " + e.Name + " send " + authLabel(before) + " now.", "A request can still choose " + name + " for itself."},
		options: []choiceOption{
			{label: "Keep " + authLabel(before) + " for every request", run: keep},
			{label: "Use " + name + " instead", run: func(m *Model) tea.Cmd {
				return m.setEnvAuth(e, module, use, "Requests to "+e.Name+" now send "+name)
			}},
		}}).open()
}

// authRow is the request's Auth row: what it sends and where that comes
// from. It shows once the environment has something to send or the request
// chose for itself.
func (m *Model) authRow(d *draft) (formRow, bool) {
	a := m.requestAuth(d)
	if a.err != nil || len(a.choices) == 0 && a.auth.Use == project.AuthNone && a.auth.From == project.AuthFromEnvironment {
		return formRow{}, false
	}
	envName := m.activeEnvName()
	note := map[string]string{
		project.AuthFromRequest:     "set for this request",
		project.AuthFromEndpoint:    "set for this endpoint",
		project.AuthFromContract:    "the contract marks it public",
		project.AuthFromEnvironment: "inherited from " + envName,
	}[a.auth.From]
	warn := a.auth.Missing
	switch {
	case a.auth.Missing:
		note = "missing in " + envName
	case a.auth.Credential() != "" && !slices.Contains(a.choices, a.auth.Use):
		note, warn = "address changed", true
	}
	return formRow{key: "auth", kind: rowAuth, label: "Auth", value: authLabel(a.auth.Use), note: note, required: warn}, true
}

// authRows are the environment's "Auth for every request…" rows, one per
// API with a base URL and something to send or a choice to undo.
func (m *Model) authRows(e project.Resource) []environmentRow {
	var modules []string
	for _, id := range m.data.moduleList {
		if e.BaseURLs[id] != "" {
			modules = append(modules, id)
		}
	}
	var rows []environmentRow
	for _, module := range modules {
		a := m.envAuthEntry(e, module)
		if a.err != nil || len(a.choices) == 0 && a.auth.Use == project.AuthNone {
			continue
		}
		label := "Auth for every request…"
		if len(modules) > 1 {
			label = "Auth for every request to " + m.moduleName(module) + "…"
		}
		rows = append(rows, environmentRow{label: label, meta: authLabel(a.auth.Use),
			open: func(m *Model) { m.modal = m.authPicker(e, module, a.choices, a.auth.Use) }})
	}
	return rows
}

// authPicker chooses what every request to module in e sends.
func (m *Model) authPicker(e project.Resource, module string, choices []string, current string) modal {
	c := &choiceModal{title: "Auth for every request to " + m.moduleName(module) + " in " + e.Name,
		lines: []string{"A request or endpoint can still choose for itself."}}
	selected := 0
	for _, use := range append(slices.Clone(choices), project.AuthNone) {
		o := choiceOption{label: authChoiceName(use), run: func(m *Model) tea.Cmd {
			return m.setEnvAuth(e, module, use, "Requests to "+e.Name+" now send "+authLabel(use))
		}}
		if use == current {
			o.tag, selected = " — current", len(c.options)
		}
		c.options = append(c.options, o)
	}
	c.open().cursor = selected
	return c
}

// authChoice is the request's Auth Choice: inherit first, then no auth,
// sign-in and each credential. A request from the contract chooses for its
// endpoint; a saved request, or one with no endpoint, for itself.
func (m *Model) authChoice(d *draft) modal {
	entry := m.requestAuth(d)
	a := entry.auth
	envName := m.activeEnvName()
	ep, route, hasEndpoint := m.draftEndpoint(d)
	forEndpoint := hasEndpoint && d.caseRes == nil && d.step == nil && d.request.Auth == ""
	c := &choiceModal{}
	var set func(m *Model, use string) error
	inherit, current := "", ""
	if forEndpoint {
		c.title, c.lines = "Auth for "+route, []string{"Every request to " + route + " follows this choice."}
		c.options = []choiceOption{{label: "Inherit from " + envName + " (" + authLabel(a.Environment) + ")"}}
		if a.Public {
			inherit = project.AuthInherit
		}
		if a.From != project.AuthFromEnvironment {
			current = a.Use
		}
		set = func(m *Model, use string) error {
			if err := project.SetEndpointAuth(m.root, ep.ModuleID, ep.Method, ep.Path, use); err != nil {
				return err
			}
			m.forgetAuth()
			m.sync()
			return nil
		}
	} else {
		parent, parentUse := envName, a.Environment
		if hasEndpoint {
			parent, parentUse = route, a.Endpoint
		}
		c.title, c.lines = "Auth for this request", []string{"Only this request follows this choice."}
		if d.caseRes != nil {
			c.title, c.lines = "Auth for "+d.caseRes.Name, []string{"Only this saved request follows this choice."}
		}
		c.options = []choiceOption{{label: "Inherit from " + parent + " (" + authLabel(parentUse) + ")"}}
		current = d.request.Auth
		set = func(m *Model, use string) error {
			d.request.Auth = use
			return nil
		}
	}
	pick := func(use string) func(m *Model) tea.Cmd {
		return func(m *Model) tea.Cmd {
			if err := set(m, use); err != nil {
				m.fail(err)
			}
			return nil
		}
	}
	c.options[0].run = pick(inherit)
	selected := 0
	for _, use := range append([]string{project.AuthNone}, entry.choicesWith(current)...) {
		o := choiceOption{label: authChoiceName(use), run: pick(use)}
		switch {
		case use == current && a.From == project.AuthFromContract:
			o.tag = " — the contract marks it public"
		case use == current && a.Missing:
			o.tag = " — missing in " + envName
		}
		if use == current {
			selected = len(c.options)
		}
		c.options = append(c.options, o)
	}
	c.open().cursor = selected
	return c
}

// choicesWith lists the auth choices with current among them, so a choice
// the environment cannot send still shows as the one made.
func (a authEntry) choicesWith(current string) []string {
	out := slices.Clone(a.choices)
	if current != "" && current != project.AuthNone && !slices.Contains(out, current) {
		out = append(out, current)
	}
	return out
}

// missingAuth explains a chosen sign-in or credential the environment does
// not have, and offers to add it or to inherit instead.
func (m *Model) missingAuth(d *draft, e project.Resource, a project.RequestAuth) (string, []string, []choiceOption) {
	ep, route, hasEndpoint := m.draftEndpoint(d)
	module := m.draftModule(d)
	name := authLabel(a.Use)
	title := name + " is missing in " + e.Name
	add := choiceOption{label: "Add " + name + " to " + e.Name + "…", run: func(m *Model) tea.Cmd {
		m.modal = m.credentialForm(e, project.SecretState{Name: name}, false)
		return nil
	}}
	if a.Use == project.AuthSignIn {
		title = e.Name + " has no sign-in"
		add = choiceOption{label: "Set up sign-in for " + e.Name + "…", run: func(m *Model) tea.Cmd {
			m.openSignIn(e.ID)
			return nil
		}}
	}
	lines := map[string][]string{
		project.AuthFromRequest:     {"This request chose " + name + " for itself."},
		project.AuthFromEndpoint:    {"Every request to " + route + " sends " + name + "."},
		project.AuthFromEnvironment: {"It is the auth for every request in " + e.Name + "."},
	}[a.From]
	if a.Use != project.AuthSignIn {
		lines = append(lines, "Credentials are kept per environment, on this computer only.")
	}
	resend := func(m *Model, err error) tea.Cmd {
		if err != nil {
			m.fail(err)
			return nil
		}
		m.forgetAuth()
		m.sync()
		return m.sendDraft(d)
	}
	switch {
	case a.From == project.AuthFromRequest:
		return title, lines, []choiceOption{add, {label: "Inherit instead", run: func(m *Model) tea.Cmd {
			d.request.Auth = ""
			return resend(m, nil)
		}}}
	case a.From == project.AuthFromEndpoint && hasEndpoint:
		inherit := ""
		if a.Public {
			inherit = project.AuthInherit
		}
		return title, lines, []choiceOption{add, {label: "Inherit instead", run: func(m *Model) tea.Cmd {
			return resend(m, project.SetEndpointAuth(m.root, ep.ModuleID, ep.Method, ep.Path, inherit))
		}}}
	}
	entry := m.envAuthEntry(e, module)
	return title, lines, []choiceOption{add, {label: "Choose the auth for every request…", run: func(m *Model) tea.Cmd {
		m.modal = m.authPicker(e, module, entry.choices, a.Use)
		return nil
	}}}
}

// movedAuth asks before a credential saved for an address the API has left
// goes to its new base URL.
func (m *Model) movedAuth(d *draft, e project.Resource, name string) (string, []string, []choiceOption) {
	module := m.draftModule(d)
	base := ""
	if review, err := project.ReviewAccess(m.root, e.ID); err == nil {
		base = project.APIAddress(review.BaseURLs[module])
	}
	lines := []string{"Requests to " + m.moduleName(module) + " in " + e.Name + " now go to " + base + "."}
	if states, err := m.credentials.Inspect(m.root, e.ID); err == nil {
		for _, s := range states {
			if s.Name == name {
				lines = append([]string{"It was saved for " + s.Binding.Destination + "."}, lines...)
			}
		}
	}
	lines = append(lines, "Sending it there revokes CLI access until you allow it again.")
	return name + " was saved for another address", lines, []choiceOption{{label: "Send " + name + " to " + base + " from now on", run: func(m *Model) tea.Cmd {
		if err := m.credentials.MoveToBase(m.root, e.ID, name); err != nil {
			m.fail(err)
			return nil
		}
		m.forgetAuth()
		m.sync()
		return m.sendDraft(d)
	}}}
}
