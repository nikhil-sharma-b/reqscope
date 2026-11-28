package tui

import (
	"fmt"
	"maps"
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
					return nil, project.Fail("not_found", "the environment chosen to copy no longer exists")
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

func (m *Model) authorize(e project.Resource) {
	r, err := project.ReviewAccess(m.root, e.ID)
	if err != nil {
		m.fail(err)
		return
	}
	lines := []string{"Reqscope's CLI will be allowed to send requests to:", ""}
	for _, id := range sortedKeys(r.BaseURLs) {
		lines = append(lines, "  "+pad(m.moduleName(id), 20)+" "+r.BaseURLs[id])
	}
	if len(r.BaseURLs) == 0 {
		lines = append(lines, quiet.Render("  no base URLs yet"))
	}
	lines = append(lines, "", bold.Render("Exact origins"))
	for _, id := range sortedKeys(r.Origins) {
		lines = append(lines, "  "+r.Origins[id])
	}
	if len(r.Bindings) > 0 {
		lines = append(lines, "", bold.Render("Protected credentials"))
		for _, name := range sortedKeys(r.Bindings) {
			lines = append(lines, "  "+name+quiet.Render("  "+r.Bindings[name]))
		}
	}
	lines = append(lines, "", quiet.Render("Changing these settings later revokes the approval. Review "+shortID(r.Fingerprint)))
	title := "Allow the CLI to use " + e.Name + "?"
	m.modal = &confirmModal{title: title, lines: lines, yes: "allow", danger: r.Classification == "production", onYes: func(m *Model) tea.Cmd {
		if err := project.ApproveAccess(m.root, r); err != nil {
			m.fail(err)
			return nil
		}
		m.ok("The CLI can now send requests to " + e.Name)
		return nil
	}}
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
	case "d":
		kind, name, _ := strings.Cut(current.key, ":")
		if kind == "base" {
			delete(ed.env.BaseURLs, name)
		}
	case "ctrl+s":
		return ed.save(m)
	case "esc":
		if ed.changed() {
			m.modal = &confirmModal{title: "Discard changes?", yes: "discard", lines: []string{"Your changes to this environment are not saved."},
				onNo: func(m *Model) tea.Cmd { m.modal = ed; return nil }}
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
			gutter = accent.Render("▌")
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
	hints := []string{hint("enter", "edit"), hint("a", "add"), hint("d", "remove"), hint("ctrl+s", "save"), hint("esc", "close")}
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

func (c *credentialList) update(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.modal = nil
	case "j", "down":
		c.cursor = min(c.cursor+1, max(0, len(c.states)-1))
	case "k", "up":
		c.cursor = max(0, c.cursor-1)
	case "n":
		m.modal = m.credentialForm(c.env, "", c.recovery)
	case "enter":
		if len(c.states) > 0 {
			m.modal = m.credentialForm(c.env, c.states[c.cursor].Name, c.recovery)
		}
	case "d":
		if len(c.states) == 0 {
			return nil
		}
		name := c.states[c.cursor].Name
		m.modal = &confirmModal{title: "Delete " + name + "?", yes: "delete", danger: true,
			lines: []string{"The stored value is erased from this machine.", quiet.Render("The CLI loses access to this environment until you allow it again.")},
			onYes: func(m *Model) tea.Cmd {
				if err := m.credentials.Delete(m.root, c.env.ID, name); err != nil {
					m.fail(err)
					return nil
				}
				m.sync()
				m.modal = m.credentialList(c.env, c.recovery)
				m.ok("Deleted " + name)
				return nil
			},
			onNo: func(m *Model) tea.Cmd { m.modal = c; return nil }}
	}
	return nil
}

func (c *credentialList) content(m *Model, width, height int) (string, []string, []string) {
	body := []string{quiet.Render("Values are kept in your system keychain and are never shown."), ""}
	if len(c.states) == 0 {
		body = append(body, "No credentials yet.")
	}
	for i, s := range c.states {
		state := sp("stored", okStyle)
		if !s.Configured {
			state = sp("missing", warnStyle)
		}
		body = append(body, row([]span{plain(pad(s.Name, width-10)), state}, width, i == c.cursor))
	}
	if c.err != "" {
		body = append(body, "", badStyle.Render(c.err))
	}
	name := c.env.Name
	if c.recovery {
		name = shortID(c.env.ID)
	}
	hints := []string{hint("n", "add")}
	if len(c.states) > 0 {
		hints = append(hints, hint("enter", "replace"), hint("d", "delete"))
	}
	return "Credentials for " + name, body, append(hints, hint("esc", "close"))
}

// credentialForm adds or replaces one credential. In recovery it shows no
// project text, since unreadable secrets cannot be redacted from it.
func (m *Model) credentialForm(e project.Resource, name string, recovery bool) modal {
	kinds := []string{"bearer", "api-key", "basic"}
	module := &formField{label: "API", input: newInput("", "module name")}
	if len(m.data.moduleList) > 0 && !recovery {
		module = &formField{label: "API", choices: m.data.moduleList}
		for _, id := range m.data.moduleList {
			module.names = append(module.names, m.moduleName(id))
		}
	}
	destination := ""
	if !recovery && len(m.data.moduleList) > 0 {
		if base := e.BaseURLs[m.data.moduleList[0]]; base != "" {
			destination = strings.TrimRight(base, "/") + "/"
		}
	}
	nameField := &formField{label: "Name", input: newInput(name, "login"), note: "Requests refer to it as {{secret:name}}"}
	value := &formField{label: "Value", input: newInput("", ""), note: "For basic, type username:password"}
	value.input.mask = true
	f := &formModal{title: "Credential for " + map[bool]string{false: e.Name, true: shortID(e.ID)}[recovery], label: "save",
		note: []string{"Stored in your system keychain. Existing values are never shown; saving replaces them."},
		fields: []*formField{
			nameField,
			{label: "Type", choices: kinds, names: []string{"bearer token", "API key", "basic auth"}},
			module,
			{label: "Sent to", input: newInput(destination, "https://api.example.com/"), note: "Exact URL, or end with /* to cover every path beneath it"},
			{label: "Placed in", choices: []string{"header", "query", "body"}},
			{label: "Field", input: newInput("Authorization", "Authorization"), note: "Header or parameter name; leave empty for a body"},
			value,
		}}
	f.cancel = func(m *Model) tea.Cmd { m.modal = m.credentialList(e, recovery); return nil }
	f.submit = func(m *Model, f *formModal) (tea.Cmd, error) {
		b := project.CredentialBinding{Name: strings.TrimSpace(f.fields[0].value()), Kind: f.fields[1].value(), Module: strings.TrimSpace(f.fields[2].value()), Destination: strings.TrimSpace(f.fields[3].value()), In: f.fields[4].value(), Field: strings.TrimSpace(f.fields[5].value())}
		secret := f.fields[6].value()
		done := func(m *Model) {
			m.sync()
			if recovery {
				m.credErr = m.credentials.Refresh(m.root)
			}
			m.modal = m.credentialList(e, recovery)
			m.ok("Saved " + b.Name + ". Allow CLI access again if the CLI needs it.")
		}
		err := m.credentials.Save(m.root, e.ID, b, secret, false)
		if pe, ok := err.(*project.Error); ok && pe.Code == "credential_unavailable" {
			m.modal = &confirmModal{title: "Keychain unavailable", yes: "keep for this session",
				lines: []string{"Your system keychain is locked or unavailable.", "Keep this credential in memory until Reqscope quits?"},
				onYes: func(m *Model) tea.Cmd {
					if err := m.credentials.Save(m.root, e.ID, b, secret, true); err != nil {
						m.fail(err)
						return nil
					}
					done(m)
					return nil
				},
				onNo: func(m *Model) tea.Cmd { m.say("Credential not saved"); return nil }}
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		done(m)
		return nil, nil
	}
	return f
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
			gutter = accent.Render("▌")
		}
		lines = append(lines, gutter+row([]span{plain(mark + e.ID)}, width-1, i == m.recoveryCursor))
	}
	active := "none"
	if m.data.activeEnv != "" {
		active = m.data.activeEnv
	}
	lines = append(lines, "", " "+quiet.Render("Requests go to ")+active)
	lines = block(lines, width, height-1)
	return append(lines, " "+strings.Join([]string{hint("j/k", "move"), hint("u", "use"), hint("c", "credentials"), hint("r", "retry"), hint("q", "quit")}, "   "))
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
