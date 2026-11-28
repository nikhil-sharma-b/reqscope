package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// The three overlays a person reaches from anywhere: the command menu for
// every action, keys help for the screen in front of them, and the
// environment picker. Each takes every key until esc closes it.

// Command menu groups. This screen, Go to and Project are always listed;
// other screens' commands appear, under the screen's name, once typing
// narrows the list.
const (
	groupHere    = "This screen"
	groupGoTo    = "Go to"
	groupProject = "Project"
)

// goToNames are the Go to rows, named for where they go.
var goToNames = map[action]string{
	actTab1: tabNames[endpointsTab], actTab4: tabNames[historyTab], actTab3: tabNames[scenariosTab],
}

// command is one row of the command menu.
type command struct {
	id    action
	group string
	label string
	key   string
}

// commands lists every action the menu offers, grouped and in order.
func (m *Model) commands() []command {
	here := contexts[m.context()]
	groups := map[string][]command{}
	order := []string{groupHere, groupGoTo, groupProject}
	for _, d := range m.keys.defs {
		switch d.id {
		case actPalette, actUp, actDown, actTop, actBottom, actPageUp, actPageDown, actFocus:
			continue
		}
		if slicesContains(d.scopes, scopeEnvs) {
			continue
		}
		c := command{id: d.id, label: d.desc}
		if len(d.keys) > 0 {
			c.key = displayKey(d.keys[0])
		}
		switch {
		case goToNames[d.id] != "":
			c.group, c.label = groupGoTo, goToNames[d.id]
		case onScreen(d, here):
			c.group = groupHere
		case d.scopes[0] == scopeGlobal || len(d.scopes) == 1 && d.scopes[0] == scopeCommand:
			c.group = groupProject
		default:
			c.group = scopeNames[home(d)]
		}
		if _, seen := groups[c.group]; !seen && !fixedGroup(c.group) {
			order = append(order, c.group)
		}
		groups[c.group] = append(groups[c.group], c)
	}
	var out []command
	for _, g := range order {
		out = append(out, groups[g]...)
	}
	return out
}

// fixedGroup is true for the groups listed before anything is typed.
func fixedGroup(g string) bool { return g == groupHere || g == groupGoTo || g == groupProject }

// onScreen is true when an action belongs to one of the screen's own scopes,
// not to those live everywhere.
func onScreen(d actionDef, here []scope) bool {
	for _, s := range d.scopes {
		if s != scopeGlobal && s != scopeNav && slicesContains(here, s) {
			return true
		}
	}
	return false
}

// home is the screen an action belongs to: its first scope other than the
// command-only one.
func home(d actionDef) scope {
	for _, s := range d.scopes {
		if s != scopeCommand {
			return s
		}
	}
	return d.scopes[0]
}

// displayKey draws a key name the way the screens show keys.
func displayKey(k string) string {
	switch k {
	case "up":
		return "↑"
	case "down":
		return "↓"
	case "left":
		return "←"
	case "right":
		return "→"
	}
	return k
}

// commandMenu searches every command. Typing filters, ↑↓ move, enter runs
// the selection, and esc clears the search before it closes.
type commandMenu struct {
	all    []command
	input  *textInput
	cursor int
}

// commandMenu opens the menu on the commands for the screen in front.
func (m *Model) commandMenu() modal {
	return &commandMenu{all: m.commands(), input: newInput("", "")}
}

func (c *commandMenu) preferredWidth() int { return 72 }

func (c *commandMenu) paste(text string) {
	c.input.insert(text)
	c.cursor = 0
}

// query is the search as typed, without surrounding space.
func (c *commandMenu) query() string { return strings.TrimSpace(c.input.String()) }

// shown is what the search leaves: with nothing typed, the three fixed
// groups; once typing, any command whose group and wording match.
func (c *commandMenu) shown() []command {
	q := strings.ToLower(c.query())
	var out []command
	for _, cmd := range c.all {
		if q == "" && fixedGroup(cmd.group) || q != "" && fuzzy(strings.ToLower(cmd.group+" "+cmd.label), q) {
			out = append(out, cmd)
		}
	}
	return out
}

func (c *commandMenu) update(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	shown := c.shown()
	nav := map[string]int{"up": -1, "down": 1, "ctrl+p": -1, "ctrl+n": 1, "pgup": -10, "pgdown": 10}
	if d, ok := nav[msg.String()]; ok {
		c.cursor = max(0, min(len(shown)-1, c.cursor+d))
		return nil
	}
	switch msg.String() {
	case "esc":
		if c.input.String() != "" {
			c.input.set("")
			c.cursor = 0
			return nil
		}
		m.modal = nil
	case "enter":
		if len(shown) == 0 {
			return nil
		}
		m.modal = nil
		return m.runCommand(shown[min(c.cursor, len(shown)-1)].id)
	default:
		if c.input.update(msg) {
			c.cursor = 0
		}
	}
	return nil
}

func (c *commandMenu) content(m *Model, width, height int) (string, []string, []string) {
	shown := c.shown()
	head := []string{accent.Render(": ") + c.input.view(width-2, true), ""}
	esc := hint("esc", "close")
	if c.input.String() != "" {
		esc = hint("esc", "clear")
	}
	if len(shown) == 0 {
		body := append(head,
			bold.Render(clip("No commands match “"+c.query()+"”", width)),
			quiet.Render(clip("Try a word from the action, e.g. send, save, environment.", width)))
		return "Commands", body, []string{esc}
	}
	c.cursor = max(0, min(c.cursor, len(shown)-1))
	var lines []string
	at := 0
	for i, cmd := range shown {
		if i == 0 || cmd.group != shown[i-1].group {
			if i > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, quiet.Render(clip(cmd.group, width)))
		}
		selected := i == c.cursor
		if selected {
			at = len(lines)
		}
		gutter, style := "  ", lipglossPlain
		if selected {
			gutter, style = "› ", bold
		}
		keyWidth := ansi.StringWidth(cmd.key)
		label := clip(cmd.label, max(1, width-2-keyWidth-2))
		fill := max(1, width-2-ansi.StringWidth(label)-keyWidth)
		lines = append(lines, row([]span{sp(gutter, accent), sp(label, style), plain(strings.Repeat(" ", fill)), sp(cmd.key, accentBold)}, width, selected))
	}
	rows := max(1, height-len(head))
	start := max(0, min(at-rows/2, len(lines)-rows))
	end := min(len(lines), start+rows)
	return "Commands", append(head, lines[start:end]...), []string{hint("enter", "run"), hint("↑↓", "move"), esc}
}

// screenNames title keys help.
var screenNames = map[string]string{
	"endpoints": "Endpoints", "saved": "Saved requests", "scenarios": "Scenarios", "history": "History",
	"environments": "Environments", "form": "Request", "response": "Response", "contract": "Contract",
}

// helpModal lists this screen's keys, including those the hint bar leaves
// out, then the keys that work everywhere. It is read-only.
func (m *Model) helpModal() modal {
	here := contexts[m.context()]
	// keyRow is one key line; a long description wraps under itself.
	keyRow := func(keys []string, desc string) []string {
		shown := make([]string, len(keys))
		for i, k := range keys {
			shown[i] = displayKey(k)
		}
		parts := wrap(desc, 56)
		out := []string{"  " + accentBold.Render(pad(strings.Join(shown, "  "), 12)) + " " + parts[0]}
		for _, p := range parts[1:] {
			out = append(out, strings.Repeat(" ", 15)+p)
		}
		return out
	}
	var screen, everywhere []string
	for _, d := range m.keys.defs {
		if len(d.keys) == 0 {
			continue
		}
		switch {
		case onScreen(d, here):
			screen = append(screen, keyRow(d.keys, d.desc)...)
		case slicesContains(d.scopes, scopeNav) || slicesContains(d.scopes, scopeGlobal):
			everywhere = append(everywhere, keyRow(d.keys, d.desc)...)
		}
	}
	everywhere = append(everywhere, keyRow([]string{"esc"}, "Go back, close or cancel; never quits")...)
	everywhere = append(everywhere, keyRow([]string{"ctrl+c"}, "Cancel what is running, or quit")...)
	var lines []string
	if len(screen) > 0 {
		lines = append(append(lines, bold.Render("This screen")), screen...)
		lines = append(lines, "")
	}
	lines = append(append(lines, bold.Render("Everywhere")), everywhere...)
	lines = append(lines, "", quiet.Render("Everything else is in the command menu: press "+m.keyName(actPalette)+"."))
	return &viewerModal{title: "Keys · " + screenNames[m.context()], lines: lines, width: 76}
}

// envPicker switches where requests go, from anywhere. note replaces the
// line above the list when the picker opens for a reason.
func (m *Model) envPicker(note string) modal {
	if note == "" {
		note = "Switching applies to the next request."
	}
	envs := m.environments()
	if len(envs) == 0 {
		note = "No environments yet."
	}
	c := &choiceModal{title: "Send requests to", lines: []string{quiet.Render(note)}, enterLabel: "switch", escLabel: "close"}
	current := 0
	for i, e := range envs {
		o := choiceOption{label: e.Name, run: func(m *Model) tea.Cmd { m.useEnv(e); return nil }}
		if e.Classification == "production" {
			o.label, o.danger = e.Name+" ▲", true
		}
		if e.ID == m.data.activeEnv {
			o.tag, current = " — in use", i
		}
		url, problem := m.baseURL(e)
		o.meta = url
		if url == "" {
			o.meta = problem
		}
		c.options = append(c.options, o)
	}
	c.options = append(c.options, choiceOption{label: manageEnvironmentsLabel, description: "Variables, credentials, origins and CLI access", gap: len(envs) > 0,
		run: func(m *Model) tea.Cmd { m.openEnvironmentManager(); return nil }})
	c.open()
	c.cursor = current
	return c
}
