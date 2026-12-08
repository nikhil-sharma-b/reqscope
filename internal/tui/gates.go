package tui

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

// A gate is where Reqscope stops a request for safety: the overlay that
// says why and how to go on, what the header names as blocking the send,
// and what the response pane says while it waits. Gates before a send
// (G1–G6) back out to the draft with nothing sent; gates after one (G7,
// G8) back out to the response.
type gate struct {
	key   string
	modal modal
	// blocked is the header's reason for G2–G4, where sending cannot go on
	// until something is fixed.
	blocked string
	// notSent is what the response pane says while a send waits.
	notSent string
	// production marks G1, G5 and G6, whose Notice is in danger; the gates
	// that wait for a fix (G2–G4) are in warn.
	production bool
}

// openGate shows g's overlay and remembers it as the gate on screen.
func (m *Model) openGate(g *gate) {
	m.gate, m.modal = g, g.modal
}

// activeGate is the gate on screen, if its overlay is still open.
func (m *Model) activeGate() *gate {
	if m.gate != nil && m.modal == m.gate.modal {
		return m.gate
	}
	return nil
}

// noticeGate is a gate drawn as a blocking Notice above the request's
// panes (G1–G6): its title and text in a bordered box, and what to answer
// with under it.
type noticeGate interface {
	notice(m *Model, width int) (title string, text, below, hints []string)
}

// inlineGate is the gate on screen when it stops d's send and draws as a
// Notice on the request screen rather than as an overlay.
func (m *Model) inlineGate(d *draft) (noticeGate, bool) {
	g := m.activeGate()
	if g == nil || d == nil || g.key != d.key || g.notSent == "" || m.screen != requestScreen || m.req != d {
		return nil, false
	}
	n, ok := g.modal.(noticeGate)
	return n, ok
}

// noticeTone is the colour of g's Notice: danger before a production send,
// warn while a send waits for a fix.
func (g *gate) noticeTone() lipglossStyle {
	if g.production {
		return badStyle
	}
	return warnStyle
}

// noticeBox is a blocking Notice across width: the tone's glyph and the
// title in the tone, then the text muted, two cells in from the border.
func noticeBox(title string, text []string, width int, tone lipglossStyle) []string {
	inner := width - 2
	side := tone.Render("│")
	line := func(s string) string { return side + "  " + pad(s, inner-3) + " " + side }
	out := []string{tone.Render("╭" + strings.Repeat("─", inner) + "╮"), line(tone.Bold(true).Render(clip("▲ "+title, inner-3)))}
	for _, t := range text {
		for _, l := range wrapStyled(t, inner-3) {
			out = append(out, line(quiet.Render(ansi.Strip(l))))
		}
	}
	return append(out, tone.Render("╰"+strings.Repeat("─", inner)+"╯"))
}

// leadText is lines up to the first blank one: what a Notice says before
// the detail an overlay would repeat.
func leadText(lines []string) []string {
	for i, l := range lines {
		if l == "" {
			return lines[:i]
		}
	}
	return lines
}

// notice is G1 as a Notice: the question and what y does, without the
// method and URL the request line already shows.
func (c *confirmModal) notice(m *Model, width int) (string, []string, []string, []string) {
	_, _, hints := c.content(m, width, 10)
	return c.title, leadText(c.lines), nil, hints
}

// notice is a gate's Choice as a Notice: its lines in the box, its options
// under it with the safe one selected.
func (c *choiceModal) notice(m *Model, width int) (string, []string, []string, []string) {
	var below []string
	for i, o := range c.options {
		below = append(below, o.inset(i == c.cursor, width, true)...)
	}
	esc := c.escLabel
	if esc == "" {
		esc = "cancel"
	}
	return c.title, c.lines, below, []string{hint("enter", "choose"), hint("↑↓", "move"), hint("esc", esc)}
}

// notice is G5 or G6 as a Notice: what to type in the box, and the
// environment field under it with ✕ when the name did not match.
func (t *typedNameModal) notice(m *Model, width int) (string, []string, []string, []string) {
	_, _, hints := t.content(m, width, 10)
	value := t.input.view(width-fieldLabel-6, true)
	if t.mismatch {
		value += "  " + badStyle.Render("✕ does not match "+t.name)
	}
	return t.title, leadText(t.lines), []string{"   " + quiet.Render(pad("environment", fieldLabel)+" ") + value}, hints
}

// gateNote is what the response pane says while d waits at a gate.
func (m *Model) gateNote(d *draft) string {
	if g := m.activeGate(); g != nil && g.key == d.key {
		return g.notSent
	}
	return ""
}

// notSent closes a gate before a send with nothing sent.
func notSent(m *Model) tea.Cmd {
	m.say("Not sent")
	return nil
}

// blockedBy opens G2, G3 or G4 when err says a send lacks an approved
// origin, a variable or a credential, and reports whether it did.
func (m *Model) blockedBy(d *draft, err error) bool {
	var pe *project.Error
	if !errors.As(err, &pe) || pe.Missing == nil {
		return false
	}
	miss := *pe.Missing
	envID := miss.Env
	if envID == "" {
		envID = m.data.activeEnv
	}
	e, ok := m.envByID(envID)
	if !ok {
		return false
	}
	cancel := choiceOption{label: "Cancel, don't send", run: notSent}
	g := &gate{key: d.key}
	c := &choiceModal{cancel: notSent}
	switch miss.Kind {
	case "origin":
		host := originHost(miss.Name)
		g.blocked, g.notSent = "origin not approved", "Not sent. The origin needs approval first."
		c.title = host + " is not approved for " + e.Name
		c.lines = []string{"Asked by " + m.asker(d) + " in environment " + e.Name + ".", "Approval is saved to the project, under", "environments › " + e.Name + " › approved origins.", "Nothing is sent until you choose."}
		c.options = []choiceOption{cancel, {label: "Approve " + host + " for " + e.Name + " and send", tag: " — saved to the project",
			run: func(m *Model) tea.Cmd {
				if err := project.ApproveOrigin(m.root, e.ID, miss.Name); err != nil {
					m.fail(err)
					return nil
				}
				m.sync()
				return m.sendDraft(d)
			}}}
	case "variable":
		g.blocked, g.notSent = "missing variable", "Not sent. A variable has no value."
		c.title = "{{" + miss.Name + "}} has no value in " + e.Name
		c.lines = slices.DeleteFunc([]string{usedBy(d.request, "{{"+miss.Name+"}}"), m.valuedElsewhere(miss.Name, e), "Set it once and it is kept for " + e.Name + "."}, func(s string) bool { return s == "" })
		c.options = []choiceOption{{label: "Set " + miss.Name + " for " + e.Name, run: func(m *Model) tea.Cmd {
			m.editEnvVariable(e, miss.Name)
			return nil
		}}, cancel}
	case "sign-in":
		g.blocked, g.notSent = "no sign-in", "Not sent. "+e.Name+" has no sign-in."
		c.title, c.lines, c.options = m.missingAuth(d, e, m.requestAuth(d).auth)
		c.options = append(c.options, cancel)
	case "credential-address":
		g.blocked, g.notSent = "address changed", "Not sent. "+miss.Name+" was saved for another address."
		c.title, c.lines, c.options = m.movedAuth(d, e, miss.Name)
		c.options = append(c.options, cancel)
	case "credential":
		g.blocked, g.notSent = "missing credential", "Not sent. A credential is missing."
		if a := m.requestAuth(d).auth; a.Missing && a.Credential() == miss.Name {
			c.title, c.lines, c.options = m.missingAuth(d, e, a)
			c.options = append(c.options, cancel)
			break
		}
		c.title = "Credential " + miss.Name + " is not in the keychain for " + e.Name
		c.lines = slices.DeleteFunc([]string{usedBy(d.request, "{{secret:"+miss.Name+"}}"), "Reqscope keeps credentials in the system keychain per", "environment and never in project files."}, func(s string) bool { return s == "" })
		c.options = []choiceOption{{label: "Add " + miss.Name + " for " + e.Name, run: func(m *Model) tea.Cmd {
			state := project.SecretState{Name: miss.Name}
			if states, err := m.credentials.Inspect(m.root, e.ID); err == nil {
				for _, candidate := range states {
					if candidate.Name == miss.Name {
						state = candidate
						break
					}
				}
			}
			m.modal = m.credentialForm(e, state, false)
			return nil
		}}, cancel}
	default:
		return false
	}
	g.modal = c.open()
	m.openGate(g)
	return true
}

// asker names the request that wants to send: its operation when it has
// one, otherwise its method and path.
func (m *Model) asker(d *draft) string {
	if ep, ok := m.data.endpoints[d.request.EndpointID]; ok {
		return ep.Method + " " + ep.Path
	}
	method, _ := m.caseRoute(d.request)
	path := d.request.URL
	if u, err := url.Parse(path); err == nil && u.Path != "" {
		path = u.Path
	}
	return method + " " + path
}

// usedBy says which part of the request uses ref.
func usedBy(r project.RequestDraft, ref string) string {
	for _, f := range r.Headers {
		if strings.Contains(f.Value, ref) {
			return "The " + f.Name + " header uses it."
		}
	}
	for _, f := range r.Query {
		if strings.Contains(f.Value, ref) {
			return "The query parameter " + f.Name + " uses it."
		}
	}
	for name, v := range r.Path {
		if strings.Contains(v, ref) {
			return "The path parameter " + name + " uses it."
		}
	}
	switch {
	case strings.Contains(r.URL, ref):
		return "The URL uses it."
	case strings.Contains(r.Body, ref):
		return "The body uses it."
	}
	for _, f := range r.Form {
		if strings.Contains(f.Value, ref) {
			return "The form field " + f.Name + " uses it."
		}
	}
	return ""
}

// valuedElsewhere names the other environments that give name a value.
func (m *Model) valuedElsewhere(name string, e project.Resource) string {
	var have []string
	for _, other := range m.environments() {
		if _, ok := other.Variables[name]; ok && other.ID != e.ID {
			have = append(have, other.Name)
		}
	}
	switch len(have) {
	case 0:
		return ""
	case 1:
		return have[0] + " has a value; " + e.Name + " does not."
	}
	return listNames(have) + " have a value; " + e.Name + " does not."
}

// originHost is how an origin reads: its host, with a port only when it
// is not the scheme's own.
func originHost(origin string) string {
	scheme, host, _ := strings.Cut(origin, "://")
	if scheme == "https" {
		return strings.TrimSuffix(host, ":443")
	}
	return strings.TrimSuffix(host, ":80")
}

// editEnvVariable opens the variable form focused on the missing value.
func (m *Model) editEnvVariable(e project.Resource, name string) {
	_, exists := e.Variables[name]
	f := m.variableForm(e, name, !exists)
	f.title, f.cursor = "Set "+name+" for "+e.Name, 1
	m.modal = f
}

// confirmProduction asks before a production send: y for a read (G1),
// the environment's name for a write (G5, G6).
func (m *Model) confirmProduction(d *draft, request project.RequestDraft, p project.PreparedRequest) {
	send := func(m *Model) tea.Cmd { return m.startSend(d.key, request, p.Fingerprint) }
	m.openGate(m.productionGate(d.key, m.filledPath(d), p, send, notSent))
}

// productionGate is G1 for a read, or G5 and G6 for a write, about to send
// p to the active environment. path names the request in a write's title;
// onNo runs when esc cancels.
func (m *Model) productionGate(key, path string, p project.PreparedRequest, onYes, onNo func(m *Model) tea.Cmd) *gate {
	env := m.activeEnvName()
	switch strings.ToUpper(p.Method) {
	case "GET", "HEAD", "OPTIONS":
		return &gate{key: key, production: true, notSent: "Not sent. Waiting for your answer.", modal: &confirmModal{
			title: "Send this request to " + env + "?", yes: "send to " + env, danger: true,
			lines: []string{"It only reads data. Press y to send or esc to cancel.", "", methodStyle(p.Method).Render(p.Method) + "  " + p.URL},
			onYes: onYes, onNo: onNo}}
	default:
		g := &gate{key: key, production: true, notSent: "Not sent. Type the environment name."}
		g.modal = &typedNameModal{gate: g, name: env, input: newInput("", env),
			title: p.Method + " " + path + " changes data in " + env,
			lines: []string{"Type " + env + " and press enter to send. esc cancels.", "Nothing is sent until the name matches.", "", methodStyle(p.Method).Render(p.Method) + "  " + p.URL},
			onYes: onYes, onNo: onNo}
		return g
	}
}

// typedNameModal sends only once the environment's name is typed exactly;
// until then enter shows ✕ and keeps the text for correction.
type typedNameModal struct {
	gate     *gate
	title    string
	lines    []string
	name     string
	input    *textInput
	mismatch bool
	onYes    func(m *Model) tea.Cmd
	onNo     func(m *Model) tea.Cmd
}

func (t *typedNameModal) preferredWidth() int { return 76 }
func (t *typedNameModal) paste(text string)   { t.input.insert(text) }

func (t *typedNameModal) update(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.modal = nil
		if t.onNo != nil {
			return t.onNo(m)
		}
		return notSent(m)
	case "enter":
		if t.input.String() == t.name {
			m.modal = nil
			return t.onYes(m)
		}
		t.mismatch = true
		t.gate.notSent = "Not sent. The name did not match."
	default:
		if t.input.update(msg) {
			t.mismatch = false
			t.gate.notSent = "Not sent. Type the environment name."
		}
	}
	return nil
}

func (t *typedNameModal) content(m *Model, width, height int) (string, []string, []string) {
	var body []string
	for _, line := range t.lines {
		body = append(body, wrapStyled(line, width)...)
	}
	label := "environment  "
	body = append(body, "", quiet.Render(label)+accent.Render("› ")+t.input.view(width-len(label)-2, true))
	if t.mismatch {
		body = append(body, strings.Repeat(" ", len(label))+badStyle.Render("✕ does not match "+t.name))
	}
	enter := quiet.Render("enter send")
	if t.input.String() == t.name {
		enter = badStyle.Bold(true).Render("enter") + " " + quiet.Render("send")
	}
	return t.title, body, []string{enter, hint("esc", "cancel")}
}

// afterResponse opens G7 when a secret came back, or G8 when a redirect
// points at another origin. Either backs out to the response.
func (m *Model) afterResponse(d *draft, ex project.Exchange) {
	if leak := ex.SecretInResponse; leak != nil {
		m.openGate(&gate{key: d.key, modal: &viewerModal{width: 76,
			title: "Response not stored: it contains the secret " + leak.Name,
			lines: wrap("Its "+m.activeEnvName()+" value came back in "+leak.Location+". It is masked here, and this response is kept out of History and saved requests. Rotate the token if the server should never return it.", 72)}})
		return
	}
	target, ok := crossOriginRedirect(ex)
	if !ok {
		return
	}
	origin, _ := project.Origin(target)
	open := choiceOption{label: "New request to the raw URL", gap: true, run: func(m *Model) tea.Cmd {
		m.newRequestTo(target)
		return nil
	}}
	if !m.originAllowed(origin) {
		open.tag = " — its origin needs approval"
	}
	m.openGate(&gate{key: d.key, modal: (&choiceModal{
		title:    fmt.Sprintf("Redirect stopped: %d to another origin", ex.Status),
		lines:    []string{"Final destination:", bold.Render(target), "", "Reqscope never follows a redirect to another origin. To call it, start a new request with the raw URL."},
		options:  []choiceOption{{label: "Stay on this response"}, open},
		escLabel: "back",
	}).open()})
}

// crossOriginRedirect is a redirect's full destination when it leaves the
// origin the request went to.
func crossOriginRedirect(ex project.Exchange) (string, bool) {
	location := headerValue(ex.Headers, "Location")
	if ex.Status < 300 || ex.Status >= 400 || location == "" {
		return "", false
	}
	base, err := url.Parse(ex.Destination)
	if err != nil {
		return "", false
	}
	next, err := url.Parse(location)
	if err != nil {
		return "", false
	}
	target := base.ResolveReference(next).String()
	from, err1 := project.Origin(ex.Destination)
	to, err2 := project.Origin(target)
	if err1 != nil || err2 != nil || from == to {
		return "", false
	}
	return target, true
}

// originAllowed reports whether the active environment already sends to
// origin: one of its base URLs, or an approved origin.
func (m *Model) originAllowed(origin string) bool {
	e, ok := m.envByID(m.data.activeEnv)
	if !ok {
		return false
	}
	if slices.Contains(e.ApprovedOrigins, origin) {
		return true
	}
	for _, base := range e.BaseURLs {
		if o, err := project.Origin(base); err == nil && o == origin {
			return true
		}
	}
	return false
}

// newRequestTo opens a new request to a raw URL.
func (m *Model) newRequestTo(raw string) {
	m.newRequest()
	m.req.request.URL = raw
	m.req.editing = nil
}
