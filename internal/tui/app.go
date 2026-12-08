// Package tui implements the interactive adapter: a list of what the project
// holds, a request editor beside the response it produced, and one line of
// keys for whatever is in front of the person.
package tui

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

type screen int

const (
	browseScreen screen = iota
	requestScreen
	// contractScreen reads one operation or schema in full; contract holds
	// its pages, the last on show.
	contractScreen
)

// placeID is one of the three places a project is organised into, in the
// order of their keys: 1 Endpoints, 2 History, 3 Scenarios.
type placeID int

const (
	endpointsPlace placeID = iota
	historyPlace
	scenariosPlace
	placeCount
)

var placeNames = [placeCount]string{endpointsPlace: "Endpoints", historyPlace: "History", scenariosPlace: "Scenarios"}
var placeContexts = [placeCount]string{endpointsPlace: "endpoints", historyPlace: "history", scenariosPlace: "scenarios"}

type flashKind int

const (
	flashInfo flashKind = iota
	flashOK
	flashErr
	flashWarn
)

// flash is the message on the right of the hint bar: the answer to the last
// key press. Every message goes on the next key; ok, info and warn also go
// once expires passes, while danger stays until it is read.
type flash struct {
	text    string
	kind    flashKind
	expires time.Time
}

// messageLife is how long ok, info and warn messages stay.
const messageLife = 4 * time.Second

// The reference size is 120 × 36. Below splitWidth each place shows one pane
// at a time; below the minimum the too-small screen stands in for everything.
const (
	splitWidth = 120
	minWidth   = 80
	minHeight  = 24
)

// busy is a request or scenario in flight; Esc cancels it.
type busy struct {
	label  string
	cancel context.CancelFunc
	// started is set for a request, whose elapsed time the hint bar shows;
	// cancelled once esc has asked it to stop.
	started   time.Time
	cancelled bool
}

// applyMsg carries work finished off the UI goroutine back to the model.
type applyMsg func(m *Model) tea.Cmd

type Model struct {
	root        string
	credentials *project.Credentials
	keys        *keymap
	width       int
	height      int
	data        workspace
	// credErr is set while the credential store cannot be read. The app then
	// shows only what cannot contain a secret until the person recovers.
	credErr error

	screen         screen
	place          placeID
	lists          [placeCount]listState
	envs           *environmentManager
	recoveryCursor int

	schemas     bool
	epCache     endpointCache
	schemaCache schemaCache
	preview     previewCache
	// endpointList keeps the Endpoints list as it was while schemas are
	// browsed, so leaving them comes back to the same row.
	endpointList listState

	contract     []*contractPage
	schemaIdx    map[string]*schemaIndex
	schemaIdxGen int

	drafts    map[string]*draft
	req       *draft
	scratchN  int
	respFocus bool
	// detailFocus puts keys on Browse's details pane, which then scrolls.
	detailFocus  bool
	detailScroll int

	history []project.Run
	marked  []string

	modal modal
	// gate is the latest safety stop; it shows while its overlay is open.
	gate *gate
	// launch is the screen before a project is open: Welcome, creating a
	// project, or a Problem. window holds the open project for this window.
	launch    launchScreen
	importing *importFlow
	window    *project.Window
	flash     flash
	busy      *busy
	// now is the clock messages expire by; nil is the system clock.
	now func() time.Time
	// spinFrame is the busy spinner's frame; ticking tells the ticker
	// goroutine a job is running or a message is waiting to expire.
	spinFrame int
	ticking   atomic.Bool

	editorDone func(text string, err error) tea.Cmd
	// editorSeq numbers editor runs so a late answer from one the person
	// stopped waiting for is dropped; editorWait is one in its own window.
	editorSeq  int
	editorWait *editorWait

	// scen is the scenario editor, over the Scenarios place.
	scen *scenarioEditor

	scenarioEvents    chan tea.Msg
	scenarioApprovals chan scenarioApproval
	scenarioPaused    bool
	// scenario is the scenario run on screen, running or finished.
	scenario *scenarioRun
	// signedIn caches each environment's sign-in until something changes it.
	signedIn map[string]project.SignInStatus
	// auths is each request's auth as last read; it is forgotten with the
	// sign-in states.
	auths map[string]authEntry
}

func New(root string, c KeyConfig) (*Model, error) {
	return NewWithCredentials(root, c, project.DefaultCredentials)
}

func NewWithCredentials(root string, c KeyConfig, credentials *project.Credentials) (*Model, error) {
	k, err := newKeymap(c)
	if err != nil {
		return nil, err
	}
	m := &Model{credentials: credentials, keys: k, width: 80, height: 24, drafts: map[string]*draft{}}
	if root == "" {
		if root, err = os.Getwd(); err != nil {
			return nil, err
		}
	}
	// Init polls the project once it is open.
	m.openFolder(root)
	m.noteKeys()
	return m, nil
}

// noteKeys says what keys.yaml asked for that no longer exists.
func (m *Model) noteKeys() {
	if len(m.keys.notes) > 0 {
		m.warn(strings.Join(m.keys.notes, " · "))
	}
}

// open loads a project for the first time. Failures here stop it opening,
// as a project that cannot be read has nothing safe to show.
func (m *Model) open() error {
	if _, err := project.Load(m.root); err != nil {
		return err
	}
	if e, err := project.RememberedEnvironment(m.root); err == nil {
		m.data.activeEnv = e.ID
	}
	m.data.gen++
	msg := loadWorkspace(m.root, m.data.activeEnv, project.Fingerprint{}, "", m.credentials, m.data.gen)
	if len(msg.errs) > 0 {
		return msg.errs[0]
	}
	m.applyLoad(msg)
	return nil
}

func Run(root, keys string, in io.Reader, out io.Writer) error {
	if root == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		// Without a project here or above, Welcome offers to make one here.
		root = cwd
		found, err := project.Discover(cwd)
		if err == nil {
			root = found
		} else if e, ok := err.(*project.Error); !ok || e.Code != "not_found" {
			return err
		}
	}
	if root != "" && filepath.Base(root) == "reqscope.yaml" {
		root = filepath.Dir(root)
	}
	if keys == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		candidate := filepath.Join(dir, "reqscope", "keys.yaml")
		if _, err = os.Stat(candidate); err == nil {
			keys = candidate
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	c, err := loadKeys(keys)
	if err != nil {
		return err
	}
	d := detectDisplay(os.Getenv, out)
	theme, warning := resolveTheme(os.Getenv, d)
	applyTheme(theme, d)
	m, err := New(root, c)
	if err != nil {
		return err
	}
	defer m.Close()
	if warning != "" && m.flash.text != "" {
		m.warn(m.flash.text + " · " + warning)
	} else if warning != "" {
		m.warn(warning)
	}
	p := tea.NewProgram(m, tea.WithInput(in), tea.WithOutput(out))
	go m.spin(p.Send)
	_, err = p.Run()
	return err
}

// Init looks for outside changes straight away, then once a second.
func (m *Model) Init() tea.Cmd { return m.poll(0) }

// Update handles a message, keeps the spinner turning while a job runs and
// lets messages expire.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(tickMsg); ok {
		m.spinFrame++
		if e := m.flash.expires; !e.IsZero() && !m.clock().Before(e) {
			m.flash = flash{}
		}
	}
	model, cmd := m.update(msg)
	m.ticking.Store(m.busy != nil || m.editorWait != nil || !m.flash.expires.IsZero() ||
		m.importing != nil && m.importing.job != nil)
	return model, cmd
}

// clock is the time messages expire by.
func (m *Model) clock() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

// tickMsg advances the busy spinner by one frame and lets a message expire.
type tickMsg struct{}

// spin ticks every 100 ms while a job runs or a message waits to expire, and
// not otherwise, so an idle screen is not redrawn. It never ends: the
// program owns it.
func (m *Model) spin(send func(tea.Msg)) {
	for range time.Tick(100 * time.Millisecond) {
		if m.ticking.Load() {
			send(tickMsg{})
		}
	}
}

func (m *Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = max(1, msg.Width), max(1, msg.Height)
	case loadedMsg:
		m.applyLoad(msg)
		return m, m.poll(pollInterval)
	case applyMsg:
		return m, msg(m)
	case importEvent:
		return m, m.finishImportWork(msg)
	case tea.PasteMsg:
		m.paste(msg.Content)
	case tea.KeyPressMsg:
		cmd := m.keyPress(msg)
		m.keepStep()
		return m, cmd
	case exchangeMsg:
		return m, m.finishSend(msg)
	case editorFinishedMsg:
		cmd := m.editorFinished(msg)
		m.keepStep()
		return m, cmd
	case scenarioPromptMsg:
		return m, m.confirmScenarioSend(msg.request)
	case scenarioProgressMsg:
		return m, m.scenarioProgress(msg)
	case scenarioFinishedMsg:
		m.finishScenario(msg)
	}
	return m, nil
}

func (m *Model) say(text string)  { m.setFlash(text, flashInfo) }
func (m *Model) ok(text string)   { m.setFlash(text, flashOK) }
func (m *Model) warn(text string) { m.setFlash(text, flashWarn) }
func (m *Model) fail(err error) {
	if err != nil {
		m.setFlash(sentence(err.Error()), flashErr)
	}
}

// setFlash replaces the message; a newer one always wins.
func (m *Model) setFlash(text string, kind flashKind) {
	f := flash{text: m.credentials.Sanitize(text), kind: kind}
	if kind != flashErr {
		f.expires = m.clock().Add(messageLife)
	}
	m.flash = f
}

// sentence capitalises a backend message for display.
func sentence(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func (m *Model) keyPress(msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	// The too-small screen changes nothing, not even the message, so the
	// screen comes back exactly as it was.
	if m.tooSmall() && key != "ctrl+c" {
		return m.tooSmallKey(msg)
	}
	m.flash = flash{}
	if key == "ctrl+c" {
		if f := m.importing; f != nil && f.job != nil {
			return f.cancelWork(m)
		}
		if m.busy != nil && m.busy.cancel != nil {
			return m.cancelBusy()
		}
		if c, ok := m.modal.(*choiceModal); ok && c.quitting() {
			return nil
		}
		return m.quit()
	}
	if m.modal != nil {
		return m.modal.update(m, msg)
	}
	if m.importing != nil {
		return m.importing.key(m, msg)
	}
	if m.editorWait != nil {
		if key == "esc" {
			m.stopWaiting()
		} else {
			m.say("Waiting for your editor. Press esc to stop waiting.")
		}
		return nil
	}
	if m.launch != nil {
		return m.launch.key(m, msg)
	}
	if m.credErr != nil {
		return m.recoveryKey(msg)
	}
	if m.envs != nil {
		return m.envs.update(m, msg)
	}
	if m.scen != nil {
		return m.scen.update(m, msg)
	}
	// A field being typed in takes Esc before a running request does.
	if handled, cmd := m.inputKey(msg); handled {
		return cmd
	}
	if m.busy != nil && key == "esc" {
		return m.cancelBusy()
	}
	if key == "esc" {
		return m.back()
	}
	id, ok := m.keys.resolve(contexts[m.context()], key)
	if !ok {
		if msg.Text != "" {
			m.say(key + " does nothing here. Press " + m.keyName(actHelp) + " to see the keys.")
		}
		return nil
	}
	return m.do(id)
}

// context names the screen in front of the person, which picks the live keys.
func (m *Model) context() string {
	if m.envs != nil {
		return "environments"
	}
	if m.scen != nil {
		return "steps"
	}
	if m.screen == contractScreen && m.contractPage() != nil {
		return "contract"
	}
	if m.screen == requestScreen && m.req != nil {
		if m.respFocus {
			return "response"
		}
		return "form"
	}
	if m.screen == browseScreen && m.place == endpointsPlace {
		if _, ok := m.selectedCase(); ok {
			return "saved"
		}
	}
	return placeContexts[m.place]
}

func (m *Model) keyName(id action) string {
	if k := m.keys.key(id); k != "" {
		return k
	}
	return ":"
}

func (m *Model) back() tea.Cmd {
	switch {
	case m.screen == contractScreen:
		m.closeContractPage()
	case m.rightFocused():
		m.focusPane(false)
	case m.screen == requestScreen:
		d := m.req
		m.keepStep()
		if d != nil && d.dirty() {
			m.askLeave(d, func(m *Model) tea.Cmd { m.leaveForScenario(d); return nil })
			return nil
		}
		if d != nil && d.returnTo != nil {
			m.leaveForScenario(d)
			return nil
		}
		m.screen = browseScreen
	case m.lists[m.place].query() != "":
		m.clearFind()
	case m.place == historyPlace && len(m.marked) > 0:
		m.marked = nil
	case m.place == endpointsPlace && m.schemas:
		m.leaveSchemas()
	}
	return nil
}

// Both screens are a left pane and a right pane: the list and its preview,
// the request and its response. Tab moves between them, and Esc steps back
// out in the same order everywhere.
func (m *Model) rightFocused() bool {
	if m.screen == requestScreen {
		return m.respFocus
	}
	return m.detailFocus
}

func (m *Model) focusPane(right bool) {
	if m.screen == requestScreen {
		m.respFocus = right
		return
	}
	m.detailFocus = right && m.listLen() > 0 && !(m.place == endpointsPlace && m.schemas)
}

// otherPane is what the focused pane's title says about the other one: the
// key that moves there and its name.
func (m *Model) otherPane(name string) string {
	return m.keyName(actFocus) + " › " + name
}

func (m *Model) paste(text string) {
	if p, ok := m.modal.(interface{ paste(string) }); ok {
		p.paste(text)
		return
	}
	if m.envs != nil {
		return
	}
	if f := m.importing; f != nil {
		if m.modal == nil && f.atEntry() {
			f.input.insert(text)
		}
		return
	}
	if p, ok := m.launch.(interface{ paste(string) }); ok && m.modal == nil {
		p.paste(text)
		return
	}
	if in := m.activeInput(); in != nil {
		in.insert(text)
		m.inputChanged()
	}
}

// do runs an action in the current context.
func (m *Model) do(id action) tea.Cmd {
	switch id {
	case actQuit:
		return m.quit()
	case actHelp:
		m.modal = m.helpModal()
	case actPalette:
		m.modal = m.actionsMenu()
	case actEnvironment:
		m.modal = m.envPicker("")
	case actGoEndpoints, actGoScenarios, actGoHistory:
		m.goToPlace(map[action]placeID{actGoEndpoints: endpointsPlace, actGoScenarios: scenariosPlace, actGoHistory: historyPlace}[id])
	case actFocus:
		if m.screen != browseScreen || m.place != historyPlace {
			m.focusPane(!m.rightFocused())
		}
	case actUp, actDown, actTop, actBottom, actPageDown, actPageUp:
		m.navigate(id)
	case actFilter:
		m.lists[m.place].startFilter()
		if m.place == historyPlace {
			m.inputChanged()
		}
	case actOpen:
		return m.openSelection()
	case actCopy:
		return m.openCopy()
	case actSignIn:
		m.openSignIn("")
	case actRenameProject:
		m.renameProject()
	case actValidateProject:
		if _, err := project.Load(m.root); err != nil {
			m.fail(err)
		} else {
			m.ok("Project files are valid")
		}
	case actReloadProject:
		m.reloadAll()
		if m.flash.kind != flashErr {
			m.ok("Project reloaded")
		}
	case actCancel:
		if m.busy != nil && m.busy.cancel != nil {
			return m.cancelBusy()
		}
		m.say("Nothing is running")
	default:
		for _, handler := range []func(action) (bool, tea.Cmd){m.contractAction, m.endpointAction, m.caseAction, m.scenarioAction, m.historyAction, m.requestAction} {
			if handled, cmd := handler(id); handled {
				return cmd
			}
		}
	}
	return nil
}

// cancelBusy stops the running request or scenario. A scenario paused on a
// production question is waiting for an answer, so cancelling also collects
// its final report.
func (m *Model) cancelBusy() tea.Cmd {
	if m.busy == nil || m.busy.cancel == nil {
		return nil
	}
	m.busy.cancel()
	m.busy.cancelled = true
	m.say("Cancelling…")
	if m.scenarioPaused {
		m.scenarioPaused = false
		m.modal = nil
		return m.awaitScenario()
	}
	return nil
}

// runCommand runs an action chosen from the command search, first moving to
// the screen where it applies.
func (m *Model) runCommand(id action) tea.Cmd {
	d := m.keys.def(id)
	if d.scopes[0] != scopeGlobal && d.scopes[0] != scopeCommand {
		m.envs = nil
	}
	// Saved requests live under their endpoints, on Endpoints.
	homes := map[scope]placeID{scopeEndpoints: endpointsPlace, scopeSaved: endpointsPlace, scopeScenarios: scenariosPlace, scopeHistory: historyPlace}
	here := contexts[m.context()]
	for _, s := range d.scopes {
		if slicesContains(here, s) {
			return m.do(id)
		}
	}
	switch s := d.scopes[0]; s {
	case scopeEndpoints, scopeSaved, scopeScenarios, scopeHistory:
		m.goToPlace(homes[s])
	case scopeRequest, scopeForm, scopeResponse:
		if m.req == nil {
			m.say("Open an endpoint or saved request first")
			return nil
		}
		m.screen = requestScreen
		m.respFocus = s == scopeResponse
	case scopeBrowse, scopeNav:
		m.screen = browseScreen
	}
	return m.do(id)
}

func slicesContains(list []scope, s scope) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func (m *Model) goToPlace(t placeID) {
	m.envs = nil
	m.scen = nil
	m.screen = browseScreen
	m.contract = nil
	m.place = t
	m.detailFocus, m.detailScroll = false, 0
	if t == historyPlace {
		m.loadHistory()
	}
}

// tooSmall is true below the smallest size the screens are drawn for.
func (m *Model) tooSmall() bool { return m.width < minWidth || m.height < minHeight }

// tooSmallKey takes keys while the window is too small: only quitting, and
// the quit question it may raise. Nothing else changes, so the screen comes
// back exactly as it was.
func (m *Model) tooSmallKey(msg tea.KeyPressMsg) tea.Cmd {
	if c, ok := m.modal.(*choiceModal); ok && c.quitting() {
		return c.update(m, msg)
	}
	if id, ok := m.keys.resolve([]scope{scopeGlobal}, msg.String()); ok && id == actQuit {
		return m.quit()
	}
	return nil
}

// tooSmallView replaces every screen while the window is under the minimum.
func (m *Model) tooSmallView(width, height int) []string {
	lines := make([]string, max(0, (height-6)/3))
	lines = append(lines,
		" "+bold.Render("Terminal too small"),
		" "+quiet.Render(fmt.Sprintf("%d × %d now · needs at least %d × %d", m.width, m.height, minWidth, minHeight)),
		"",
		" Make the window larger to continue.",
		" Nothing is lost; the screen returns as it was.",
	)
	for i := range lines {
		lines[i] = clip(lines[i], width)
	}
	out := block(lines, width, max(0, height-1))
	return append(out, pad(" "+m.hint(m.keyName(actQuit), "quit", hintPrimary), width))
}

func (m *Model) View() tea.View {
	width, height := max(1, m.width), max(1, m.height)
	var lines []string
	switch {
	case m.tooSmall():
		lines = m.tooSmallView(width, height)
	case m.importing != nil:
		lines = m.importing.view(m, width, height)
	case m.launch != nil:
		lines = m.launchView(width, height)
	case m.credErr != nil && m.root != "":
		lines = m.recoveryView(width, height)
	case m.root == "":
		lines = block(nil, width, height)
	default:
		lines = m.workspaceView(width, height)
	}
	_, inline := m.inlineGate(m.req)
	if c, ok := m.modal.(*choiceModal); m.modal != nil && m.environmentForm() == nil && !(inline && !m.tooSmall()) && (!m.tooSmall() || ok && c.quitting()) {
		lines = m.overlay(lines, width, height)
	}
	content := toASCII(m.credentials.Sanitize(strings.Join(lines, "\n")))
	v := tea.NewView(content)
	v.AltScreen = true
	// A custom theme may set the screen ground and text colour; the terminal
	// palette leaves both to the terminal.
	v.BackgroundColor, v.ForegroundColor = themeGround()
	if m.root != "" && m.credErr == nil {
		v.WindowTitle = m.credentials.Sanitize(m.data.snapshot.Manifest.Name) + " — Reqscope"
	}
	return v
}

// workspaceView is the shell: the header on rows 1–2, the place's panes,
// and the hint bar on the last row.
func (m *Model) workspaceView(width, height int) []string {
	if m.envs != nil {
		return m.environmentView(width, height)
	}
	bodyHeight := height - 3
	var body []string
	if m.scen != nil {
		lines := append(m.header(width), m.scenarioEditorView(width, bodyHeight)...)
		return append(lines, m.composeBar(m.scenarioEditorHints(), nil, width))
	}
	if m.screen == requestScreen && m.req != nil {
		body = m.requestView(width, bodyHeight)
	} else if m.screen == contractScreen && m.contractPage() != nil {
		body = m.contractView(width, bodyHeight)
	} else {
		body = m.browseView(width, bodyHeight)
	}
	lines := m.header(width)
	lines = append(lines, block(body, width, bodyHeight)...)
	return append(lines, m.hintBar(width))
}

// header names the project and the places, and says where a request will go:
// the environment and its resolved base URL, then what blocks sending, if
// anything. Production is the loudest thing here. As the window narrows,
// "sends to" goes first, then the places shrink to their numbers, then the
// URL is cut in the middle; the environment is never dropped.
func (m *Model) header(width int) []string {
	e, hasEnv := m.envByID(m.data.activeEnv)
	production := hasEnv && e.Classification == "production"
	edge := ruleStyle
	if production {
		edge = badStyle
	}
	rule := edge.Render(strings.Repeat("─", width))

	name := bold.Render(m.data.snapshot.Manifest.Name)
	placeList := func(compact bool) string {
		var parts []string
		for t := range placeCount {
			n := strconv.Itoa(int(t) + 1)
			switch {
			case t == m.place:
				parts = append(parts, quiet.Render(n)+" "+accentBold.Render(placeNames[t]))
			case compact:
				parts = append(parts, quiet.Render(n))
			default:
				parts = append(parts, quiet.Render(n+" "+placeNames[t]))
			}
		}
		return strings.Join(parts, "  ")
	}
	full, compact := placeList(false), placeList(true)

	var chip, url, problem string
	urlStyle := bold
	switch {
	case !hasEnv:
		chip = warnStyle.Render("no environment yet")
	case production:
		chip, urlStyle = prod.Render("▲ PRODUCTION"), badStyle
	default:
		chip = infoBadge.Render("● " + e.Name)
	}
	if hasEnv {
		url, problem = m.baseURL(e)
	}
	if g := m.activeGate(); g != nil && g.blocked != "" {
		problem = g.blocked
	}
	if f := m.importing; f != nil && f.job != nil && f.choice != nil {
		problem = "origin not approved"
	}
	right := func(sendsTo bool, u string) string {
		s := chip
		if sendsTo && hasEnv {
			s = quiet.Render("sends to") + " " + s
		}
		if u != "" {
			s += " " + urlStyle.Render(u)
		}
		if problem != "" {
			s += " " + warnStyle.Render("▲ "+problem)
		}
		return s
	}
	line := func(left, right string) string {
		gap := width - 2 - ansi.StringWidth(left) - ansi.StringWidth(right)
		return pad(" "+left+strings.Repeat(" ", max(1, gap))+right, width)
	}
	fits := func(left, right string) bool {
		return ansi.StringWidth(left)+ansi.StringWidth(right)+3 <= width
	}
	if m.place == historyPlace {
		left := name + "  " + full
		for _, sendsTo := range []bool{true, false} {
			room := width - 4 - ansi.StringWidth(left) - ansi.StringWidth(right(sendsTo, ""))
			if url != "" && room >= 12 {
				return []string{line(left, right(sendsTo, middle(url, room))), rule}
			}
		}
	}
	for _, c := range [][2]string{
		{name + "  " + full, right(true, url)},
		{name + "  " + full, right(false, url)},
		{name + "  " + compact, right(false, url)},
	} {
		if fits(c[0], c[1]) {
			return []string{line(c[0], c[1]), rule}
		}
	}
	// The URL is cut in the middle, keeping its host and its last part.
	for _, left := range []string{name + "  " + compact, compact} {
		room := width - 4 - ansi.StringWidth(left) - ansi.StringWidth(right(false, ""))
		if url != "" && room >= 12 {
			r := right(false, middle(url, room))
			return []string{line(left, r), rule}
		}
		if url == "" && fits(left, right(false, "")) {
			return []string{line(left, right(false, "")), rule}
		}
	}
	r := right(false, "")
	if fits(compact, r) {
		return []string{line(compact, r), rule}
	}
	return []string{" " + clip(r, max(0, width-1)), rule}
}

// middle cuts text to width columns from its middle.
func middle(text string, width int) string {
	if ansi.StringWidth(text) <= width {
		return text
	}
	r := []rune(text)
	tail := (width - 1) / 3
	head := width - 1 - tail
	if head < 1 || len(r) < head+tail {
		return clip(text, width)
	}
	return string(r[:head]) + ellipsis() + string(r[len(r)-tail:])
}

// baseURL is where requests to the API in front of the person go in env,
// with variables resolved, and what stops a request getting there.
func (m *Model) baseURL(e project.Resource) (url, problem string) {
	module := m.headerModule(e)
	if module == "" {
		return "", ""
	}
	if m.data.reviewEnv == e.ID {
		url = m.data.review.BaseURLs[module]
		if m.data.reviewErr != nil {
			problem = strings.ToLower(clip(m.data.reviewErr.Error(), 40))
		}
	}
	if url == "" {
		url = m.expandVars(e, e.BaseURLs[module])
	}
	if url == "" {
		return "", "no base URL"
	}
	return url, problem
}

// headerModule picks the API the header speaks for: the open request's, the
// selected endpoint's, or the first with a base URL in env.
func (m *Model) headerModule(e project.Resource) string {
	if m.screen == requestScreen && m.req != nil && m.req.request.Module != "" {
		return m.req.request.Module
	}
	if m.place == endpointsPlace && !m.schemas {
		if ep, ok := m.selectedEndpoint(); ok {
			return ep.ModuleID
		}
	}
	for _, id := range m.data.moduleList {
		if e.BaseURLs[id] != "" {
			return id
		}
	}
	if keys := sortedKeys(e.BaseURLs); len(keys) > 0 {
		return keys[0]
	}
	if len(m.data.moduleList) > 0 {
		return m.data.moduleList[0]
	}
	return ""
}

// expandVars fills {{variables}} from the project and env, leaving secrets
// and unknown names as they are.
func (m *Model) expandVars(e project.Resource, s string) string {
	return templateParam.ReplaceAllStringFunc(s, func(t string) string {
		if !strings.HasPrefix(t, "{{") {
			return t
		}
		name := strings.TrimSpace(t[2 : len(t)-2])
		if strings.HasPrefix(name, "secret:") {
			return t
		}
		if v, ok := e.Variables[name]; ok {
			return v
		}
		if v, ok := m.data.snapshot.Manifest.Variables[name]; ok {
			return v
		}
		return t
	})
}

// hintTone is how loudly a hint's key is drawn.
type hintTone int

const (
	hintPlain hintTone = iota
	hintPrimary
	hintDanger
)

// hint is one key and what it does in the hint bar: the primary action's key
// in the accent colour, a destructive or production one in danger.
func (m *Model) hint(key, label string, tone hintTone) string {
	k := bold.Render(key)
	switch tone {
	case hintPrimary:
		k = keyStyle.Render(key)
	case hintDanger:
		k = badStyle.Bold(true).Render(key)
	}
	return k + " " + faint.Render(label)
}

// hintBar is the last row: at most four hints for what has focus, ? last
// when there is room for it among the four, and one message on the right.
// A message wins over hints, which drop from the right before ? does.
func (m *Model) hintBar(width int) string {
	hints := m.footerHints()
	var help []string
	// A blocking Notice holds the keys; ? waits until it is answered.
	_, stopped := m.inlineGate(m.req)
	if k := m.keys.key(actHelp); k != "" && len(hints) < maxHints && !stopped {
		help = []string{m.hint(k, "all keys", hintPlain)}
	}
	return m.composeBar(hints, help, width)
}

// maxHints is how many hints the hint bar shows, ? included.
const maxHints = 4

// composeBar lays out hints, then help, then the message on the right.
func (m *Model) composeBar(hints, help []string, width int) string {
	return composeBarMessage(hints, help, width, m.message())
}

// hintGap separates hints in the hint bar.
const hintGap = "    "

func composeBarMessage(hints, help []string, width int, msg string) string {
	compose := func(left, msg string) string {
		if msg == "" {
			return pad(" "+left, width)
		}
		gap := width - 2 - ansi.StringWidth(left) - ansi.StringWidth(msg)
		return " " + left + strings.Repeat(" ", max(1, gap)) + msg + " "
	}
	for n := len(hints); n >= 0; n-- {
		left := strings.Join(append(hints[:n:n], help...), hintGap)
		need := ansi.StringWidth(left) + 2
		if msg != "" {
			need += ansi.StringWidth(msg) + 3
		}
		if need <= width {
			return compose(left, msg)
		}
	}
	left := strings.Join(help, "")
	if room := width - ansi.StringWidth(left) - 5; msg != "" && room >= 12 {
		return compose(left, clip(msg, room))
	}
	if msg != "" {
		return pad(" "+clip(msg, width-2), width)
	}
	return pad(" "+left, width)
}

// message is the last answer, or the job in flight when nothing newer has
// been said.
func (m *Model) message() string {
	if m.flash.text != "" {
		text := strings.Join(strings.Fields(m.flash.text), " ")
		switch m.flash.kind {
		case flashOK:
			return okStyle.Render("✓ " + text)
		case flashErr:
			return badStyle.Render("✕ " + text)
		case flashWarn:
			return warnStyle.Render("▲ " + text)
		}
		return infoStyle.Render("ℹ " + text)
	}
	spinner := accent.Render(spinnerFrames[m.spinFrame%len(spinnerFrames)])
	if w := m.editorWait; w != nil {
		if w.key != "" {
			return spinner + " Editing body in $EDITOR…"
		}
		return spinner + " Editing in $EDITOR…"
	}
	if m.busy != nil {
		s := spinner + " " + m.busy.label
		if !m.busy.started.IsZero() {
			s = infoStyle.Render("ℹ ") + s + " " + fmt.Sprintf("%.1f s", m.clock().Sub(m.busy.started).Seconds())
			if m.screen == requestScreen {
				// The hint bar there already says esc cancels.
				return s
			}
		}
		if m.busy.cancel != nil {
			s += quiet.Render(" esc to cancel")
		}
		return s
	}
	return m.requestStanding()
}

// footerHints are the hints for what has focus, at most three before ?, the
// primary action first.
func (m *Model) footerHints() []string {
	if m.context() == "contract" {
		return m.contractHints()
	}
	if m.screen == requestScreen && m.req != nil {
		return m.requestHints()
	}
	if m.screen == browseScreen {
		if hints := m.browseHints(); hints != nil {
			return hints
		}
	}
	chain := contexts[m.context()]
	type item struct {
		order int
		id    action
		text  string
	}
	var items []item
	seen := map[action]bool{}
	production := false
	if e, ok := m.envByID(m.data.activeEnv); ok && e.Classification == "production" {
		production = true
	}
	for _, s := range chain {
		for _, d := range m.keys.defs {
			if d.footer == 0 || seen[d.id] || len(d.keys) == 0 || !slicesContains(d.scopes, s) {
				continue
			}
			seen[d.id] = true
			if d.id == actHelp || d.id == actPalette || !m.hintApplies(d.id) {
				continue
			}
			label := d.label
			if d.id == actOpen {
				label = m.openLabel()
			}
			items = append(items, item{d.footer, d.id, label})
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].order < items[j].order })
	if len(items) > 3 {
		items = items[:3]
	}
	out := make([]string, len(items))
	for i, it := range items {
		tone := hintPlain
		switch {
		case production && (it.id == actSend || it.id == actRunCase || it.id == actRunScenario):
			tone = hintDanger
		case i == 0:
			tone = hintPrimary
		}
		out[i] = m.hint(m.keys.key(it.id), it.text, tone)
	}
	return out
}

// openLabel says what enter does on the list in front of the person.
func (m *Model) openLabel() string {
	if m.importFirst() {
		return "import a spec"
	}
	if m.place == historyPlace && len(m.marked) == 2 {
		return "compare"
	}
	return [placeCount]string{endpointsPlace: "open request", historyPlace: "open run", scenariosPlace: "edit"}[m.place]
}

// browseHints are the states of a list whose hints are not the scope's
// usual ones: the preview pane in focus, a find that matched nothing, and a
// saved request, whose other actions are in the command menu.
func (m *Model) browseHints() []string {
	switch {
	case m.place == historyPlace:
		return m.historyHints()
	case m.detailFocus:
		label := m.openLabel()
		if _, ok := m.selectedEndpoint(); ok {
			label = "view contract"
		}
		return []string{m.hint(m.keyName(actOpen), label, hintPrimary), m.hint(m.keyName(actFocus), "back to list", hintPlain), m.hint("↑↓", "scroll", hintPlain)}
	case m.listLen() == 0 && m.lists[m.place].query() != "" && !m.lists[m.place].filtering:
		hints := []string{m.hint("esc", "clear find", hintPrimary)}
		if k := m.keys.key(actEnvironment); k != "" {
			hints = append(hints, m.hint(k, "environment", hintPlain))
		}
		return hints
	case m.place == endpointsPlace && m.schemas && !m.lists[m.place].filtering:
		var hints []string
		if m.listLen() > 0 {
			hints = append(hints, m.hint(m.keyName(actOpen), "open schema", hintPrimary))
		}
		if k := m.keys.key(actFilter); k != "" {
			hints = append(hints, m.hint(k, "find", hintPlain))
		}
		return append(hints, m.hint("esc", "back to Endpoints", hintPlain))
	case m.place == scenariosPlace && len(m.data.scenarios) == 0:
		return []string{m.hint(m.keyName(actOpen), "create", hintPrimary)}
	case m.place == scenariosPlace && m.listLen() > 0 && !m.lists[m.place].filtering:
		tone := hintPlain
		if e, ok := m.envByID(m.data.activeEnv); ok && e.Classification == "production" {
			tone = hintDanger
		}
		hints := []string{m.hint(m.keyName(actOpen), "open steps", hintPrimary)}
		if k := m.keys.key(actRunScenario); k != "" {
			hints = append(hints, m.hint(k, "run", tone))
		}
		return append(hints, m.hint(m.keyName(actPalette), "actions", hintPlain))
	case m.context() == "saved":
		tone := hintPlain
		if e, ok := m.envByID(m.data.activeEnv); ok && e.Classification == "production" {
			tone = hintDanger
		}
		hints := []string{m.hint(m.keyName(actOpen), "open request", hintPrimary)}
		if k := m.keys.key(actRunCase); k != "" {
			hints = append(hints, m.hint(k, "run", tone))
		}
		return append(hints, m.hint(m.keyName(actPalette), "actions", hintPlain))
	}
	return nil
}

// hintApplies hides keys that cannot do anything right now, so the footer
// never advertises a dead end.
func (m *Model) hintApplies(id action) bool {
	empty := m.listLen() == 0
	if m.importFirst() {
		switch id {
		case actOpen:
			return true
		case actImport, actNewRequest:
			return false
		}
	}
	switch id {
	case actOpen, actContract, actRunCase, actEditCase, actDuplicateCase, actDeleteCase,
		actRunScenario, actCheckScenario, actApproveLogins, actDeleteScenario,
		actPin, actCompare, actDeleteRun:
		return !empty
	case actSchemas:
		return len(m.data.specs) > 0
	case actFilter:
		return !empty || m.lists[m.place].query() != ""
	case actAttach, actBodyType:
		return false
	case actMethodCycle:
		return m.req != nil && m.req.request.EndpointID == ""
	case actRemove:
		row, ok := m.currentRow()
		return ok && (row.kind == rowValue || row.kind == rowBody && row.value != "")
	case actAdd:
		row, ok := m.currentRow()
		return ok && row.section != ""
	case actBody:
		return m.req != nil && m.req.request.BodyType != "form" && m.req.request.BodyType != "multipart"
	}
	return true
}

// importFirst is true on Endpoints before any spec is imported, where enter
// imports.
func (m *Model) importFirst() bool {
	return m.screen == browseScreen && m.place == endpointsPlace && !m.schemas && len(m.data.specs) == 0 && len(m.data.cases) == 0
}

// overlay dims the screen and floats the modal in its centre.
func (m *Model) overlay(base []string, width, height int) []string {
	box := m.modalBox(width, height)
	if len(box) == 0 {
		return base
	}
	boxWidth := ansi.StringWidth(box[0])
	x := max(0, (width-boxWidth)/2)
	y := max(0, (height-len(box))/2)
	out := make([]string, len(base))
	for i, line := range base {
		plain := ansi.Strip(line)
		if i < y || i >= y+len(box) {
			out[i] = quiet.Faint(true).Render(plain)
			continue
		}
		left := ansi.Cut(plain, 0, x)
		right := ansi.Cut(plain, x+boxWidth, width)
		out[i] = quiet.Faint(true).Render(left) + box[i-y] + quiet.Faint(true).Render(right)
	}
	return out
}

// waitFor runs work off the UI goroutine while the footer says what is
// happening; the result is applied on the UI goroutine.
func (m *Model) waitFor(label string, work func() applyMsg) tea.Cmd {
	m.busy = &busy{label: label}
	return func() tea.Msg {
		apply := work()
		return applyMsg(func(m *Model) tea.Cmd {
			m.busy = nil
			return apply(m)
		})
	}
}
