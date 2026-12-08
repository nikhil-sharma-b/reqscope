package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

// environmentManager sits over the current place without changing its
// selection, request draft or focus.
type environmentManager struct {
	envID       string
	listCursor  int
	editCursor  int
	credentials []project.SecretState
	pageHeight  int
}

type environmentRow struct {
	label, tag, meta string
	note             string
	warning          bool
	production       bool
	gap              bool
	envID            string
	variable         *string
	open             func(*Model)
}

const manageEnvironmentsLabel = "Manage environments…"

func (m *Model) openEnvironmentManager() {
	if m.envs != nil {
		return
	}
	m.envs = &environmentManager{}
	m.envs.selectEnvironment(m, m.data.activeEnv)
}

func (em *environmentManager) selectEnvironment(m *Model, id string) {
	for i, e := range m.environments() {
		if e.ID == id {
			em.listCursor = i
			return
		}
	}
}

func (em *environmentManager) listRows(m *Model) []environmentRow {
	envs := m.environments()
	rows := make([]environmentRow, 0, len(envs)+2)
	for _, e := range envs {
		url, _ := m.baseURL(e)
		r := environmentRow{label: e.Name, meta: url, envID: e.ID, production: e.Classification == "production",
			open: func(m *Model) {
				em.envID, em.editCursor = e.ID, 0
				em.credentials, _ = m.credentials.Inspect(m.root, e.ID)
			}}
		if e.ID == m.data.activeEnv {
			r.tag = " — in use"
		}
		if r.production {
			r.label += " ▲"
			r.tag += " — production"
		}
		if url == "" {
			r.warning = true
			r.note = "▲ No base URL: requests can't be sent until you set one"
			if len(nonEmpty(e.BaseURLs)) > 0 {
				r.note = "▲ No base URL for " + m.moduleName(m.headerModule(e))
			}
		}
		rows = append(rows, r)
	}
	return append(rows,
		environmentRow{label: "Origins and CLI access…", gap: true, open: (*Model).openAccessManager},
		environmentRow{label: "New environment…", open: func(m *Model) { m.newEnvironment() }},
	)
}

func (em *environmentManager) detailRows(m *Model, e project.Resource) []environmentRow {
	rows := make([]environmentRow, 0, len(e.Variables)+4)
	for _, name := range sortedKeys(e.Variables) {
		rows = append(rows, environmentRow{label: name, meta: e.Variables[name], variable: &name,
			open: func(m *Model) { m.modal = m.variableForm(e, name, false) }})
	}
	credentials := environmentRow{label: fmt.Sprintf("Credentials (%d)…", len(em.credentials)),
		open: func(m *Model) { m.modal = m.credentialList(e, false) }}
	if len(em.credentials) == 1 {
		binding := em.credentials[0].Binding
		if origin, err := project.Origin(binding.Destination); err == nil {
			placement := strings.TrimSpace(binding.Field + " " + binding.In)
			credentials.note = placement + " · " + originHost(origin)
		}
	}
	status := m.signInStatus(e.ID)
	signIn := environmentRow{label: "Sign-in…", note: m.signInText(status), warning: status.Moved, open: func(m *Model) { m.openSignIn(e.ID) }}
	rows = append(rows,
		environmentRow{label: "Add variable", gap: len(e.Variables) > 0, open: func(m *Model) { m.modal = m.variableForm(e, "", true) }},
		signIn,
		credentials,
	)
	rows = append(rows, m.authRows(e)...)
	return append(rows,
		environmentRow{label: "Base URL and classification…", open: func(m *Model) { m.editEnv(e) }},
		environmentRow{label: "Delete environment…", open: func(m *Model) { m.deleteEnvironment(e) }},
	)
}

func (em *environmentManager) update(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	e, detail := m.envByID(em.envID)
	if msg.String() == "esc" {
		if detail {
			em.selectEnvironment(m, em.envID)
			em.envID = ""
		} else {
			m.envs = nil
		}
		return nil
	}
	var rows []environmentRow
	var cursor *int
	if detail {
		rows, cursor = em.detailRows(m, e), &em.editCursor
	} else {
		rows, cursor = em.listRows(m), &em.listCursor
	}
	*cursor = max(0, min(*cursor, len(rows)-1))
	current := rows[*cursor]
	if msg.String() == "enter" {
		current.open(m)
		return nil
	}
	id, _ := m.keys.resolve(contexts["environments"], msg.String())
	switch id {
	case actUp:
		*cursor = max(0, *cursor-1)
	case actDown:
		*cursor = min(len(rows)-1, *cursor+1)
	case actTop:
		*cursor = 0
	case actBottom:
		*cursor = len(rows) - 1
	case actPageDown:
		*cursor = environmentPage(rows, *cursor, 1, em.pageHeight)
	case actPageUp:
		*cursor = environmentPage(rows, *cursor, -1, em.pageHeight)
	case actQuit, actEnvironment, actHelp, actPalette, actGoEndpoints, actGoScenarios, actGoHistory:
		return m.do(id)
	}
	return nil
}

// selectedVariable is the variable row under the cursor, when the screen
// shows one environment.
func (em *environmentManager) selectedVariable(m *Model) (project.Resource, string, bool) {
	e, ok := m.envByID(em.envID)
	if !ok {
		return project.Resource{}, "", false
	}
	rows := em.detailRows(m, e)
	if v := rows[max(0, min(em.editCursor, len(rows)-1))].variable; v != nil {
		return e, *v, true
	}
	return project.Resource{}, "", false
}

// variableMenu is the : menu on a variable: edit it, or delete it after a
// Choice that keeps it by default.
func (m *Model) variableMenu(e project.Resource, name string) modal {
	return (&choiceModal{title: name, lines: []string{quiet.Render("Variable in " + e.Name)}, other: searchCommands, options: []choiceOption{
		{label: "Rename or change value…", run: func(m *Model) tea.Cmd { m.modal = m.variableForm(e, name, false); return nil }},
		{label: "Delete…", run: func(m *Model) tea.Cmd { m.deleteVariable(e, name); return nil }},
		allCommands(),
	}}).open()
}

func environmentPage(rows []environmentRow, cursor, step, height int) int {
	for remaining := max(1, height); remaining > 0; {
		next := cursor + step
		if next < 0 || next >= len(rows) {
			break
		}
		remaining--
		if row := rows[min(cursor, next)]; row.note != "" {
			remaining--
		}
		if rows[max(cursor, next)].gap {
			remaining--
		}
		cursor = next
	}
	return cursor
}

func (m *Model) environmentView(width, height int) []string {
	bodyHeight := height - 3
	contentWidth := width - 4
	top := 3
	if width >= splitWidth {
		contentWidth, top = 64, 5
	}
	margin := strings.Repeat(" ", (width-contentWidth)/2)
	contentHeight := bodyHeight - top - 1
	var title string
	var body, hints []string
	if f := m.environmentForm(); f != nil {
		title, body, hints = f.content(m, contentWidth, contentHeight)
	} else {
		title, body, hints = m.envs.content(m, contentWidth, contentHeight)
	}
	lines := append(m.header(width), block(nil, width, top)...)
	body = append([]string{bold.Render(clip(title, contentWidth))}, body...)
	for i, line := range body {
		body[i] = margin + line
	}
	lines = append(lines, block(body, width, bodyHeight-top)...)
	return append(lines, m.composeBar(hints, nil, width))
}

func (m *Model) environmentForm() *formModal {
	f, ok := m.modal.(*formModal)
	if m.envs != nil && ok && f.fullScreen {
		return f
	}
	return nil
}

func (em *environmentManager) content(m *Model, width, height int) (string, []string, []string) {
	title := "Environments"
	header := []string{quiet.Render("Environment settings are stored in the project. Secrets never are."), ""}
	var below []string
	var rows []environmentRow
	cursor := em.listCursor
	hints := []string{hint("enter", "edit"), hint("↑↓", "move"), hint("esc", "back")}
	if e, ok := m.envByID(em.envID); ok {
		title, rows, cursor = e.Name, em.detailRows(m, e), em.editCursor
		class := "not production"
		if e.Classification == "production" {
			class = "▲ production"
		}
		url, _ := m.baseURL(e)
		if url == "" {
			url = warnStyle.Render("▲ No base URL")
		} else {
			url = quiet.Render(middle(url, width-ansi.StringWidth(class)-3))
		}
		header = []string{url + quiet.Render(" · "+class), "", section("Variables")}
		below = []string{"", quiet.Render("Variables fill {{name}} in paths, headers and bodies.")}
		if rows[min(cursor, len(rows)-1)].variable != nil {
			if k := m.keys.key(actPalette); k != "" {
				hints = append(hints, hint(k, "actions"))
			}
		}
	} else {
		rows = em.listRows(m)
	}
	var lines []string
	selectedLine := 0
	selectedNote := false
	for i, r := range rows {
		if r.gap {
			lines = append(lines, "")
		}
		gutter := "  "
		style := bold
		selected := i == min(cursor, len(rows)-1)
		if selected {
			selectedLine, selectedNote = len(lines), r.note != ""
			gutter = "› "
		}
		if r.production {
			style = badStyle.Bold(true)
		}
		meta := middle(r.meta, width/2)
		label := clip(r.label, width-2-ansi.StringWidth(r.tag)-ansi.StringWidth(meta)-2)
		gap := max(2, width-2-ansi.StringWidth(label+r.tag+meta))
		lines = append(lines, row([]span{sp(gutter, accent), sp(label, style), sp(r.tag, quiet),
			plain(strings.Repeat(" ", gap)), sp(meta, quiet)}, width, selected))
		if r.note != "" {
			style := quiet
			if r.warning {
				style = warnStyle
			}
			lines = append(lines, "  "+style.Render(clip(r.note, width-2)))
		}
	}
	room := max(1, height-len(header)-len(below))
	em.pageHeight = room
	offset := max(0, selectedLine-room+1)
	if selectedNote {
		offset = max(0, selectedLine-room+2)
	}
	body := append(header, lines[offset:min(len(lines), offset+room)]...)
	return title, append(body, below...), hints
}
