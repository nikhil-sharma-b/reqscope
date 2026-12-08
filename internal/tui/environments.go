package tui

import (
	"fmt"
	"maps"
	"net/url"
	"slices"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/google/uuid"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

func (m *Model) deleteEnvironment(e project.Resource) {
	bases, vars := len(nonEmpty(e.BaseURLs)), len(e.Variables)
	lines := []string{
		"This removes the environment from the project:",
		fmt.Sprintf("  %d base URL%s and %d variable%s", bases, plural(bases, "", "s"), vars, plural(vars, "", "s")),
		"CLI access is revoked.",
		"Stored credentials stay on this machine.",
	}
	if m.data.activeEnv == e.ID {
		lines = append(lines, "It is in use. Choose an environment before sending again.")
	}
	m.modal = (&choiceModal{title: "Delete " + e.Name + "?", lines: lines, options: []choiceOption{
		{label: "Keep " + e.Name},
		{label: "Delete " + e.Name, destructive: true, danger: true, consequence: "can't be undone",
			run: func(m *Model) tea.Cmd {
				if _, err := project.DeleteEnvironment(m.root, e.ID, e.Revision, false); err != nil {
					m.fail(err)
					return nil
				}
				m.envs.envID = ""
				if m.data.activeEnv == e.ID {
					m.data.activeEnv = ""
				}
				m.sync()
				m.ok("Deleted " + e.Name)
				return nil
			}},
	}}).open()
}

func (m *Model) newEnvironment() {
	copyFrom := &formField{label: "Copy from", choices: []string{""}, names: []string{"None"}, cycle: true}
	for _, e := range m.environments() {
		copyFrom.choices = append(copyFrom.choices, e.ID)
		copyFrom.names = append(copyFrom.names, e.Name+" (variables only)")
	}
	module := m.headerModule(project.Resource{})
	if module == "" {
		module = "api"
	}
	f := &formModal{title: "New environment", fullScreen: true, label: "create",
		note: []string{"New environments are not production. Credentials are never copied."},
		fields: []*formField{
			{label: "Name", input: newInput("", "qa")},
			{label: "Base URL", input: newInput("", "https://…")},
			copyFrom,
		},
		submit: func(m *Model, f *formModal) (tea.Cmd, error) {
			e := project.Environment{ID: uuid.NewString(), Name: strings.TrimSpace(f.fields[0].value()),
				Classification: "nonproduction", BaseURLs: map[string]string{}, Variables: map[string]string{}}
			if url := strings.TrimSpace(f.fields[1].value()); url != "" {
				e.BaseURLs[module] = url
			}
			if id := copyFrom.value(); id != "" {
				source, ok := m.envByID(id)
				if !ok {
					return nil, project.Fail("not_found", "the environment chosen to copy no longer exists; choose another to copy from")
				}
				maps.Copy(e.Variables, source.Variables)
			}
			if err := project.SaveEnvironment(m.root, e, "", false, false); err != nil {
				return nil, err
			}
			m.envs.envID = ""
			m.sync()
			m.envs.selectEnvironment(m, e.ID)
			m.ok("Created " + e.Name)
			return nil, nil
		},
	}
	m.modal = f
}

func (m *Model) variableForm(e project.Resource, name string, isNew bool) *formModal {
	title := "Rename variable in " + e.Name
	note := []string{"Names are unique per environment. Requests use {{name}} to fill in the value."}
	if isNew {
		title = "Add variable in " + e.Name
	} else if m.envs != nil {
		note = append(note, "Renaming does not update references to {{"+name+"}}.")
	}
	initialValue := e.Variables[name]
	if isNew && name == "" {
		initialValue = ""
	}
	nameField := &formField{label: "Name", input: newInput(name, "name")}
	return &formModal{title: title, fullScreen: m.envs != nil,
		note:   note,
		fields: []*formField{nameField, {label: "Value", input: newInput(initialValue, "")}},
		submit: func(m *Model, f *formModal) (tea.Cmd, error) {
			key := strings.TrimSpace(nameField.value())
			f.errAt = nil
			_, exists := e.Variables[key]
			switch {
			case key == "":
				f.errAt, f.cursor = nameField, 0
				return nil, project.Fail("invalid_input", "enter a variable name")
			case exists && (isNew || key != name):
				f.errAt, f.cursor = nameField, 0
				return nil, project.Fail("invalid_input", "already used in %s", e.Name)
			}
			next := e.Environment
			next.Variables = maps.Clone(e.Variables)
			if !isNew {
				delete(next.Variables, name)
			}
			next.Variables[key] = f.fields[1].value()
			if err := project.SaveEnvironment(m.root, next, e.Revision, false, false); err != nil {
				return nil, err
			}
			m.sync()
			if m.envs != nil {
				for i, n := range sortedKeys(next.Variables) {
					if n == key {
						m.envs.editCursor = i
						break
					}
				}
			}
			m.ok("Saved " + e.Name)
			return nil, nil
		},
	}
}

func (m *Model) deleteVariable(e project.Resource, name string) {
	m.modal = (&choiceModal{title: "Delete " + name + "?", lines: []string{
		"Requests in " + e.Name + " will no longer get {{" + name + "}} from this environment.",
	}, options: []choiceOption{
		{label: "Keep " + name},
		{label: "Delete " + name, destructive: true, danger: true, run: func(m *Model) tea.Cmd {
			next := e.Environment
			next.Variables = maps.Clone(e.Variables)
			delete(next.Variables, name)
			if err := project.SaveEnvironment(m.root, next, e.Revision, false, false); err != nil {
				m.fail(err)
				return nil
			}
			m.sync()
			m.ok("Deleted " + name)
			return nil
		}},
	}}).open()
}

func (m *Model) useEnv(e project.Resource) {
	if err := project.SelectEnvironment(m.root, e.ID); err != nil {
		m.fail(err)
		return
	}
	m.data.activeEnv = e.ID
	m.sync()
	msg := "Now sending to " + e.Name
	if k := m.keys.key(actEnvironment); k != "" {
		msg += " · " + k + " to switch back"
	}
	m.ok(msg)
}

// envEditor edits the name, classification and base URLs together.
type envEditor struct {
	original project.Resource
	env      project.Environment
	cursor   int
	editing  *textInput
	editKey  string
	err      string
	offset   int
}

func (m *Model) editEnv(e project.Resource) {
	working := e.Environment
	working.BaseURLs = maps.Clone(e.BaseURLs)
	m.modal = &envEditor{original: e, env: working}
}

func (ed *envEditor) changed() bool {
	a, b := ed.original.Environment, ed.env
	return a.Name != b.Name || a.Classification != b.Classification || !maps.Equal(a.BaseURLs, b.BaseURLs)
}

func nonEmpty(in map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range in {
		if v != "" {
			out[k] = v
		}
	}
	return out
}

func (ed *envEditor) rows(m *Model) []formRow {
	production := "no"
	if ed.env.Classification == "production" {
		production = "yes, ask before every send"
	}
	rows := []formRow{
		{key: "name", label: "Name", value: ed.env.Name, ghost: "required", kind: rowValue},
		{key: "class", label: "Production", value: production, kind: rowValue},
	}
	for _, id := range m.envModules(ed.env) {
		rows = append(rows, formRow{key: "base:" + id, section: "Base URLs", label: m.moduleName(id), value: ed.env.BaseURLs[id], ghost: "not set", kind: rowValue})
	}
	rows = append(rows, formRow{key: "add:base", section: "Base URLs", label: "+ add", kind: rowAdd})
	return rows
}

func (ed *envEditor) preferredWidth() int { return 84 }

func (ed *envEditor) paste(text string) {
	if ed.editing != nil {
		ed.editing.insert(text)
	}
}

func (ed *envEditor) update(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	rows := ed.rows(m)
	ed.cursor = max(0, min(ed.cursor, len(rows)-1))
	current := rows[ed.cursor]
	key := msg.String()
	if ed.editing != nil {
		switch key {
		case "enter":
			ed.commit(m, ed.editKey, ed.editing.String())
			ed.editing = nil
		case "esc":
			ed.editing = nil
		default:
			ed.editing.update(msg)
		}
		return nil
	}
	ed.err = ""
	switch key {
	case "j", "down", "tab":
		ed.cursor = min(len(rows)-1, ed.cursor+1)
	case "k", "up", "shift+tab":
		ed.cursor = max(0, ed.cursor-1)
	case "g", "home":
		ed.cursor = 0
	case "G", "end":
		ed.cursor = len(rows) - 1
	case "enter", "e":
		if current.key == "class" {
			if ed.env.Classification == "production" {
				ed.env.Classification = "nonproduction"
			} else {
				ed.env.Classification = "production"
			}
			return nil
		}
		placeholder := ""
		switch current.key {
		case "add:base":
			placeholder = "api=https://api.example.com"
		}
		if strings.HasPrefix(current.key, "base:") {
			placeholder = "https://…"
		}
		ed.editing, ed.editKey = newInput(current.value, placeholder), current.key
		if current.kind == rowAdd {
			ed.editing.set("")
		}
	case "a":
		ed.cursor = len(rows) - 1
		ed.editing, ed.editKey = newInput("", "api=https://api.example.com"), "add:base"
	case "ctrl+s":
		return ed.save(m)
	case "esc":
		if ed.changed() {
			m.modal = (&choiceModal{title: "Discard changes to " + ed.original.Name + "?", back: ed,
				lines: []string{"Your changes to this environment are not saved."},
				options: []choiceOption{
					{label: "Keep editing"},
					{label: "Discard changes", consequence: "can't be undone", destructive: true, run: func(m *Model) tea.Cmd { m.modal = nil; return nil }},
				}}).open()
			return nil
		}
		m.modal = nil
	}
	return nil
}

func (ed *envEditor) commit(m *Model, key, value string) {
	kind, name, _ := strings.Cut(key, ":")
	switch kind {
	case "name":
		ed.env.Name = strings.TrimSpace(value)
	case "base":
		ed.env.BaseURLs[name] = strings.TrimSpace(value)
	case "add":
		k, v := splitPair(value, "=")
		if k == "" {
			return
		}
		// A module's display name maps back to its ID.
		for id, title := range m.data.modules {
			if title == k {
				k = id
				break
			}
		}
		ed.env.BaseURLs[k] = v
	}
}

func (ed *envEditor) save(m *Model) tea.Cmd {
	e := ed.env
	e.BaseURLs = nonEmpty(e.BaseURLs)
	if err := project.ValidateEnvironment(e); err != nil {
		ed.err = sentence(err.Error())
		return nil
	}
	revision := ed.original.Revision
	lower := ed.original.Classification == "production" && e.Classification != "production"
	finish := func(m *Model, lower bool) tea.Cmd {
		if err := project.SaveEnvironment(m.root, e, revision, false, lower); err != nil {
			ed.err = sentence(err.Error())
			m.modal = ed
			return nil
		}
		m.modal = nil
		m.sync()
		m.ok("Saved " + e.Name)
		return nil
	}
	if err := project.SaveEnvironment(m.root, e, revision, true, lower); err != nil {
		ed.err = sentence(err.Error())
		return nil
	}
	if lower {
		m.modal = (&choiceModal{title: "Stop treating " + e.Name + " as production?", back: ed,
			lines: []string{"Requests will no longer ask before sending to production. Its CLI access approval is removed."},
			options: []choiceOption{
				{label: "Keep as production", run: func(*Model) tea.Cmd {
					ed.env.Classification = ed.original.Classification
					return nil
				}},
				{label: "Mark as not production", destructive: true, consequence: "removes production protection",
					run: func(m *Model) tea.Cmd { return finish(m, true) }},
			},
		}).open()
		return nil
	}
	if ed.original.Classification != "production" && e.Classification == "production" {
		m.modal = (&choiceModal{title: "▲ Mark " + e.Name + " as production?", back: ed,
			lines: []string{"Every send to " + e.Name + " will ask you to confirm, and CLI runs will need --confirm."},
			options: []choiceOption{
				{label: "Keep as not production", run: func(*Model) tea.Cmd {
					ed.env.Classification = ed.original.Classification
					return nil
				}},
				{label: "Mark as production", destructive: true, danger: true, consequence: "sends ask first",
					run: func(m *Model) tea.Cmd { return finish(m, false) }},
			},
		}).open()
		return nil
	}
	return finish(m, false)
}

func (ed *envEditor) content(m *Model, width, height int) (string, []string, []string) {
	rows := ed.rows(m)
	ed.cursor = max(0, min(ed.cursor, len(rows)-1))
	labelWidth := 10
	for _, r := range rows {
		if r.kind == rowValue {
			labelWidth = max(labelWidth, ansi.StringWidth(r.label))
		}
	}
	labelWidth = min(labelWidth, 24)
	var lines []string
	cursorLine := 0
	section := ""
	for i, r := range rows {
		if r.section != section {
			section = r.section
			lines = append(lines, "", " "+bold.Render(section))
		}
		if i == ed.cursor {
			cursorLine = len(lines)
		}
		selected := i == ed.cursor
		gutter := " "
		if selected {
			gutter = accent.Render("›")
		}
		if r.kind == rowAdd {
			if selected && ed.editing != nil {
				lines = append(lines, gutter+" "+ed.editing.view(width-2, true))
				continue
			}
			lines = append(lines, gutter+row([]span{sp(" "+r.label, quiet)}, width-1, selected))
			continue
		}
		spans := []span{plain(" " + pad(r.label, labelWidth) + "  ")}
		if selected && ed.editing != nil {
			lines = append(lines, gutter+row(spans, labelWidth+3, true)+ed.editing.view(width-labelWidth-4, true))
			continue
		}
		switch {
		case r.key == "class" && ed.env.Classification == "production":
			spans = append(spans, sp(r.value, delStyle))
		case r.value != "":
			spans = append(spans, plain(r.value))
		default:
			style := quiet
			if strings.HasPrefix(r.key, "base:") {
				style = warnStyle
			}
			spans = append(spans, sp(r.ghost, style))
		}
		lines = append(lines, gutter+row(spans, width-1, selected))
	}
	if ed.err != "" {
		lines = append(lines, "")
		for _, line := range wrap(ed.err, width) {
			lines = append(lines, badStyle.Render(line))
		}
	}
	if cursorLine < ed.offset {
		ed.offset = cursorLine
	}
	if cursorLine >= ed.offset+height {
		ed.offset = cursorLine - height + 1
	}
	ed.offset = max(0, min(ed.offset, len(lines)-height))
	lines = lines[ed.offset:]
	title := "Edit " + ed.original.Name
	hints := []string{hint("enter", "edit"), hint("a", "add"), hint("ctrl+s", "save"), hint("esc", "close")}
	if ed.editing != nil {
		hints = []string{hint("enter", "done"), hint("esc", "cancel edit")}
	} else if rows[ed.cursor].key == "class" {
		hints[0] = hint("enter", "toggle")
	}
	return title, lines, hints
}

// credentialList shows which credentials an environment holds, never
// their values.
type credentialList struct {
	env      project.Resource
	states   []project.SecretState
	cursor   int
	pos      string
	err      string
	recovery bool
}

func (m *Model) credentialList(e project.Resource, recovery bool) modal {
	states, err := m.credentials.Inspect(m.root, e.ID)
	if m.envs != nil && m.envs.envID == e.ID && !recovery {
		m.envs.credentials = states
	}
	c := &credentialList{env: e, states: states, recovery: recovery}
	if err != nil {
		c.err = sentence(err.Error())
	}
	sort.Slice(c.states, func(i, j int) bool { return c.states[i].Name < c.states[j].Name })
	return c
}

func (c *credentialList) preferredWidth() int { return 64 }
func (c *credentialList) scrollNote() string  { return c.pos }

func (c *credentialList) update(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.modal = nil
	case "j", "down":
		c.cursor = min(c.cursor+1, len(c.states))
	case "k", "up":
		c.cursor = max(0, c.cursor-1)
	case "enter":
		// The last row adds a credential; the others open their actions.
		if c.cursor >= len(c.states) {
			m.modal = m.credentialForm(c.env, project.SecretState{}, c.recovery)
			return nil
		}
		m.modal = c.actions(c.states[c.cursor])
	}
	return nil
}

// actions lists what can be done with one credential: replace its value, or
// delete it after a Choice that keeps it by default.
func (c *credentialList) actions(s project.SecretState) modal {
	return (&choiceModal{title: s.Name, back: c, options: []choiceOption{
		{label: "Replace the value…", run: func(m *Model) tea.Cmd { m.modal = m.credentialForm(c.env, s, c.recovery); return nil }},
		{label: "Delete…", run: func(m *Model) tea.Cmd { m.modal = c.confirmDelete(s.Name); return nil }},
	}}).open()
}

// confirmDelete asks before a credential's value leaves this machine, with
// Keep selected.
func (c *credentialList) confirmDelete(name string) modal {
	return (&choiceModal{title: "Delete " + name + "?", back: c,
		lines: []string{"The CLI loses access to this environment until you allow it again."},
		options: []choiceOption{{label: "Keep credential"}, {
			label: "Delete", destructive: true, danger: true, consequence: "remove the value from this machine",
			run: func(m *Model) tea.Cmd {
				if err := m.credentials.Delete(m.root, c.env.ID, name); err != nil {
					m.fail(err)
					return nil
				}
				m.forgetAuth()
				m.sync()
				m.modal = m.credentialList(c.env, c.recovery)
				m.ok("Deleted " + name)
				return nil
			}}}}).open()
}

func (c *credentialList) content(m *Model, width, height int) (string, []string, []string) {
	var body []string
	for _, line := range wrap("Values stay in the system keychain or in memory for this session.", width) {
		body = append(body, quiet.Render(line))
	}
	body = append(body, "")
	if len(c.states) == 0 {
		body = append(body, "No credentials yet.", "")
	}
	var rows []string
	for i, s := range c.states {
		state := sp("system keychain", okStyle)
		if s.SessionOnly {
			state = sp("session only", quiet)
		}
		if !s.Configured {
			state = sp("missing", warnStyle)
		}
		rows = append(rows, row([]span{sp(gutter(i == c.cursor), accent), plain(pad(middle(s.Name, width-19), width-18)), state}, width, i == c.cursor))
	}
	if len(c.states) > 0 {
		rows = append(rows, "")
	}
	rows = append(rows, row([]span{sp(gutter(c.cursor == len(c.states)), accent), plain("Add credential…")}, width, c.cursor == len(c.states)))
	room := max(1, height-len(body))
	cursorRow := c.cursor
	if c.cursor == len(c.states) && len(c.states) > 0 {
		cursorRow++
	}
	scroll := max(0, cursorRow-room+1)
	body = append(body, scrollLines(rows, &scroll, room, &c.pos)...)
	if c.err != "" {
		body = append(body, "", badStyle.Render(c.err))
	}
	name := c.env.Name
	if c.recovery {
		name = shortID(c.env.ID)
	}
	hints := []string{hint("enter", "choose"), hint("↑↓", "move"), hint("esc", "close")}
	return "Credentials for " + name, body, hints
}

// credentialForm adds or replaces one credential. In recovery it shows no
// project text, since unreadable secrets cannot be redacted from it.
func (m *Model) credentialForm(e project.Resource, existing project.SecretState, recovery bool) modal {
	const session = "session"
	kinds := []string{"bearer", "api-key", "basic"}
	title := "New credential for "
	if existing.Binding.Name != "" {
		title = "Replace credential for "
	}
	binding := existing.Binding
	if recovery {
		binding = project.CredentialBinding{}
	}
	destination, moduleID := binding.Destination, binding.Module
	field := binding.Field
	if field == "" && binding.In != "body" {
		field = "Authorization"
	}
	if !recovery && moduleID == "" {
		moduleID = m.headerModule(e)
		if review, err := project.ReviewAccess(m.root, e.ID); err == nil {
			destination = review.BaseURLs[moduleID]
			if u, err := url.Parse(destination); err == nil && u.IsAbs() {
				u.RawQuery, u.ForceQuery = "", false
				destination = u.String()
			}
		}
	}
	module := &formField{label: "API", input: newInput(moduleID, "module name")}
	if !recovery && len(m.data.moduleList) > 0 {
		module = &formField{label: "API", choices: m.data.moduleList, cycle: true}
		for i, id := range module.choices {
			module.names = append(module.names, m.moduleName(id))
			if id == moduleID {
				module.choice = i
			}
		}
		if binding.Module != "" && module.value() != binding.Module {
			module = &formField{label: "API", input: newInput(moduleID, "module name")}
		}
	}
	placements := []string{"header", "query"}
	if binding.In == "body" {
		placements = append(placements, "body")
	}
	nameField := &formField{label: "Name", input: newInput(existing.Name, "api-token"), note: "Requests show it by this name"}
	value := &formField{label: "Value", input: newInput("", ""), note: "For basic, type username:password"}
	value.input.mask = true
	kind := &formField{label: "Type", choices: kinds, names: []string{"bearer token", "API key", "basic auth"}, choice: max(0, slices.Index(kinds, binding.Kind))}
	target := &formField{label: "Sent to", input: newInput(destination, "https://api.example.com/"), note: "Exact origin and path"}
	placement := &formField{label: "Send as", choices: placements, choice: max(0, slices.Index(placements, binding.In))}
	fieldName := &formField{label: "Field", input: newInput(field, "header or query parameter name")}
	storage := &formField{label: "Keep it", choices: []string{"keychain", session}, names: []string{"In the system keychain", "For this session only"},
		cycle: true, note: "Session values are forgotten on quit and unavailable to the CLI"}
	if existing.SessionOnly {
		storage.choice = slices.Index(storage.choices, session)
	}
	notes := []string{"The value never goes into project files or History.", "Saving replaces any existing value and revokes CLI access for this environment."}
	// A credential is sent with every request to its API, so it takes the
	// API's base URL. Recovery shows no project text and a legacy broad
	// binding keeps its typed address; one kept for a narrower address, such
	// as a protected import, keeps it unless the person widens it.
	bases := map[string]string{}
	if review, err := project.ReviewAccess(m.root, e.ID); err == nil {
		bases = review.BaseURLs
	}
	legacy := recovery || binding.In == "body" || strings.Contains(binding.Destination, "*")
	var scope *formField
	fields := []*formField{nameField, kind, module}
	switch base := project.APIAddress(bases[binding.Module]); {
	case legacy:
		fields = append(fields, target)
	case binding.Destination != "" && !project.CoversBase(binding.Destination, base):
		scope = &formField{label: "Sent", choices: []string{binding.Destination}, names: []string{"Only to " + binding.Destination}}
		if base != "" {
			scope.choices = append(scope.choices, base)
			scope.names = append(scope.names, "With every request to "+base)
		}
		fields = append(fields, scope)
	}
	fields = append(fields, placement, fieldName, value, storage)
	f := &formModal{title: title + map[bool]string{false: e.Name, true: shortID(e.ID)}[recovery], label: "save", fields: fields}
	f.notes = func() []string {
		if legacy || scope != nil {
			return notes
		}
		base := project.APIAddress(bases[strings.TrimSpace(module.value())])
		if base == "" {
			return append([]string{"Set a base URL for this API before adding its credential."}, notes...)
		}
		return append([]string{"Sent with every request to " + base}, notes...)
	}
	f.cancel = func(m *Model) tea.Cmd { m.modal = m.credentialList(e, recovery); return nil }
	f.submit = func(m *Model, f *formModal) (tea.Cmd, error) {
		b := project.CredentialBinding{
			Name: strings.TrimSpace(nameField.value()), Kind: kind.value(), Module: strings.TrimSpace(module.value()),
			Destination: strings.TrimSpace(target.value()), In: placement.value(), Field: strings.TrimSpace(fieldName.value()),
		}
		switch {
		case scope != nil:
			b.Destination = scope.value()
		case !legacy:
			b.Destination = project.APIAddress(bases[b.Module])
			if b.Destination == "" {
				return nil, project.Fail("invalid_input", "set a base URL for %s first, under Base URL and classification", m.moduleName(b.Module))
			}
		}
		// Existing broad bindings can be rotated in place. New bindings must be narrow.
		if b != binding && (b.In == "body" || strings.Contains(b.Destination, "*")) {
			return nil, project.Fail("invalid_input", "choose a header or query parameter and an exact destination path")
		}
		states, err := m.credentials.Inspect(m.root, e.ID)
		if err != nil {
			return nil, err
		}
		_, cli, err := project.InspectApprovals(m.root)
		if err != nil {
			return nil, err
		}
		replace := slices.ContainsFunc(states, func(s project.SecretState) bool { return s.Name == b.Name })
		sessionOnly := storage.value() == session
		if !replace && !cli[e.ID] {
			return nil, m.saveCredential(f, e, b, value.value(), sessionOnly, recovery)
		}
		title, action := "Save credential?", "Save and revoke CLI access"
		lines := []string{"Saving revokes this environment's CLI access until you allow it again."}
		if replace {
			title, action = "Replace "+b.Name+"?", "Replace credential"
			lines = append([]string{"The existing credential value will be replaced."}, lines...)
		}
		m.modal = (&choiceModal{title: title, lines: lines, back: f,
			options: []choiceOption{{label: "Cancel, back to form"}, {label: action, destructive: true,
				run: func(m *Model) tea.Cmd {
					if err := m.saveCredential(f, e, b, value.value(), sessionOnly, recovery); err != nil {
						f.err = sentence(err.Error())
					}
					return nil
				}}}}).open()
		return nil, nil
	}
	return f
}

func (m *Model) saveCredential(back *formModal, e project.Resource, b project.CredentialBinding, value string, sessionOnly, recovery bool) error {
	// The environment's auth is settled when this save makes the credential
	// cover its API: when it is new, or widened from a narrower address.
	before, coveredBefore := "", false
	if !recovery {
		before = m.envAuth(e, b.Module)
		if states, err := m.credentials.Inspect(m.root, e.ID); err == nil {
			review, _ := project.ReviewAccess(m.root, e.ID)
			coveredBefore = slices.ContainsFunc(states, func(s project.SecretState) bool {
				return s.Name == b.Name && project.CoversBase(s.Binding.Destination, review.BaseURLs[s.Binding.Module])
			})
		}
	}
	err := m.credentials.Save(m.root, e.ID, b, value, sessionOnly)
	if pe, ok := err.(*project.Error); !sessionOnly && ok && pe.Code == "credential_unavailable" {
		m.modal = (&choiceModal{title: "Keychain unavailable", back: back,
			lines: []string{"Nothing was saved.", "A session value is forgotten when you quit.", "To save it, unlock the keychain and retry from the form."},
			options: []choiceOption{{label: "Keep " + b.Name + " for this session only",
				run: func(m *Model) tea.Cmd {
					if err := m.saveCredential(back, e, b, value, true, recovery); err != nil {
						back.err = sentence(err.Error())
					}
					return nil
				}}, {label: "Cancel, back to form"}}}).open()
		return nil
	}
	if err != nil {
		return err
	}
	m.sync()
	if recovery {
		m.credErr = m.credentials.Refresh(m.root)
	}
	m.forgetAuth()
	m.modal = m.credentialList(e, recovery)
	if sessionOnly {
		m.ok("Keeping " + b.Name + " for this session only")
	} else {
		m.ok("Saved " + b.Name + " in the system keychain")
	}
	if review, err := project.ReviewAccess(m.root, e.ID); !recovery && !coveredBefore && err == nil && project.CoversBase(b.Destination, review.BaseURLs[b.Module]) {
		m.settleDefault(e, b.Module, project.AuthSecret(b.Name), before, "Requests to "+e.Name+" now send "+b.Name)
	}
	return nil
}

// recoveryView is shown while stored credentials cannot be read. It shows
// environment IDs only: any other project text could hold a secret that,
// unread, cannot be redacted.
func (m *Model) recoveryView(width, height int) []string {
	lines := []string{
		"",
		" " + badStyle.Bold(true).Render("Reqscope cannot read your stored credentials."),
		" " + quiet.Render("Unlock your system keychain and press r to retry,"),
		" " + quiet.Render("or replace a credential for this session only."),
		"",
		" " + bold.Render("Environments"),
	}
	envs := m.data.snapshot.Environments
	m.recoveryCursor = max(0, min(m.recoveryCursor, len(envs)-1))
	for i, e := range envs {
		mark := "  "
		if e.ID == m.data.activeEnv {
			mark = "● "
		}
		gutter := " "
		if i == m.recoveryCursor {
			gutter = accent.Render("›")
		}
		lines = append(lines, gutter+row([]span{plain(mark + e.ID)}, width-1, i == m.recoveryCursor))
	}
	active := "none"
	if m.data.activeEnv != "" {
		active = m.data.activeEnv
	}
	lines = append(lines, "", " "+quiet.Render("Requests go to ")+active)
	lines = block(lines, width, height-1)
	return append(lines, " "+strings.Join([]string{hint("j/k", "move"), hint("u", "use"), hint("c", "credentials"), hint("r", "retry"), hint("q", "quit")}, hintGap))
}

func (m *Model) recoveryKey(msg tea.KeyPressMsg) tea.Cmd {
	envs := m.data.snapshot.Environments
	cursor := &m.recoveryCursor
	*cursor = max(0, min(*cursor, len(envs)-1))
	switch msg.String() {
	case "q":
		return tea.Quit
	case "j", "down":
		*cursor = min(*cursor+1, max(0, len(envs)-1))
	case "k", "up":
		*cursor = max(0, *cursor-1)
	case "g":
		*cursor = 0
	case "G":
		*cursor = max(0, len(envs)-1)
	case "u", "enter":
		if len(envs) > 0 {
			e := envs[*cursor]
			if err := project.SelectEnvironment(m.root, e.ID); err != nil {
				m.fail(err)
				return nil
			}
			m.data.activeEnv = e.ID
		}
	case "c":
		if len(envs) > 0 {
			m.modal = m.credentialList(envs[*cursor], true)
		}
	case "r":
		m.credErr = m.credentials.Refresh(m.root)
		if m.credErr == nil {
			m.reloadAll()
			m.ok("Credentials readable again")
		}
	}
	return nil
}
