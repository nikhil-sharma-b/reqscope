package tui

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
	"go.yaml.in/yaml/v3"
)

// A launch screen is what the person sees before a project is open: Welcome,
// creating a project, choosing a folder, and each Problem that stops a
// project opening. It fills the screen without the header, in a column 60
// cells wide.
type launchScreen interface {
	view(m *Model, width int) []string
	hints(m *Model) []string
	key(m *Model, msg tea.KeyPressMsg) tea.Cmd
}

// launchWidth is the width of a launch screen's column.
const launchWidth = 60

// launchView places the launch screen's column a quarter of the way down,
// centred, with its hints on the last row.
func (m *Model) launchView(width, height int) []string {
	x := max(2, (width-launchWidth)/2)
	w := min(launchWidth, width-x-2)
	content := m.launch.view(m, w)
	top := max(1, height/4)
	if top+len(content) > height-2 {
		top = max(0, height-2-len(content))
	}
	lines := make([]string, top, top+len(content))
	for _, l := range content {
		lines = append(lines, clip(strings.Repeat(" ", x)+l, width))
	}
	return append(block(lines, width, height-1), m.composeBar(m.launch.hints(m), nil, width))
}

// isQuit is true for the global quit key.
func (m *Model) isQuit(msg tea.KeyPressMsg) bool {
	id, ok := m.keys.resolve([]scope{scopeGlobal}, msg.String())
	return ok && id == actQuit
}

// openFolder opens the project in dir, or offers to make one there.
func (m *Model) openFolder(dir string) tea.Cmd {
	dir = expandHome(strings.TrimSpace(dir))
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if _, err := os.Stat(filepath.Join(dir, "reqscope.yaml")); errors.Is(err, fs.ErrNotExist) {
		m.showWelcome(dir)
		return nil
	}
	return m.openProject(dir)
}

// openProject holds the project for this window, finishes a save cut short,
// and loads it. Whatever stops it becomes a Problem with a way out.
func (m *Model) openProject(root string) tea.Cmd {
	retry := func(m *Model) tea.Cmd { return m.openFolder(root) }
	w, err := project.OpenWindow(root)
	if err != nil {
		m.launch = m.problemFor(root, err, retry)
		return nil
	}
	restored, err := project.Recover(root)
	if err != nil {
		w.Close()
		m.launch = m.problemFor(root, err, retry)
		return nil
	}
	m.root = root
	if err := m.open(); err != nil {
		m.root = ""
		w.Close()
		m.launch = m.problemFor(root, err, retry)
		return nil
	}
	old := m.window
	m.window, m.launch = w, nil
	old.Close()
	rememberRecent(root, m.data.snapshot.Manifest.Name, m.clock())
	if restored > 0 {
		m.ok(fmt.Sprintf("Restored %d unsaved change%s from last session", restored, plural(restored, "", "s")))
	}
	return m.poll(0)
}

// Close lets go of the open project so another window may open it.
func (m *Model) Close() {
	m.window.Close()
	m.window = nil
}

// expandHome reads a leading ~ as the home folder, as a shell would.
func expandHome(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, path[1:])
		}
	}
	return path
}

// launchChoices is the Choice list on Welcome and on a Problem: ↑↓ move,
// enter picks, q quits, as nothing is open yet to lose.
type launchChoices struct {
	options []choiceOption
	cursor  int
}

func (c *launchChoices) hints(m *Model) []string {
	return []string{m.hint("enter", "choose", hintPrimary), m.hint("↑↓", "move", hintPlain), m.hint(m.keyName(actQuit), "quit", hintPlain)}
}

func (c *launchChoices) key(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	switch {
	case moveChoice(&c.cursor, len(c.options), msg.String()):
	case msg.String() == "enter":
		return c.options[c.cursor].run(m)
	case m.isQuit(msg):
		return tea.Quit
	}
	return nil
}

// welcome offers what can be done in a folder with no project: import a
// spec, create an empty project, or reopen a recent one.
type welcome struct {
	launchChoices
	dir    string
	recent int
}

// showWelcome opens Welcome for dir, a folder with no project.
func (m *Model) showWelcome(dir string) {
	w := &welcome{dir: dir}
	w.options = []choiceOption{
		{label: "Import an API spec", description: "Swagger UI link, OpenAPI URL or file. Sets the project up.",
			run: func(m *Model) tea.Cmd { m.showCreate(dir, true, w); return nil }},
		{label: "Create an empty project", description: "Adds reqscope.yaml here. Import specs later.", gap: true,
			run: func(m *Model) tea.Cmd { m.showCreate(dir, false, w); return nil }},
	}
	w.recent = len(w.options)
	now := m.clock()
	for _, r := range loadRecent() {
		path := r.Path
		w.options = append(w.options, choiceOption{label: r.Name, meta: homePath(path) + " · " + ago(r.Opened, now),
			run: func(m *Model) tea.Cmd { return m.openFolder(path) }})
	}
	m.launch = w
}

// view draws the choices, recent projects under their own heading.
func (w *welcome) view(m *Model, width int) []string {
	lines := []string{bold.Render("Reqscope")}
	for _, l := range wrap("There's no project in "+homePath(w.dir)+" yet.", width) {
		lines = append(lines, quiet.Render(l))
	}
	lines = append(lines, "")
	for i, o := range w.options {
		if i == w.recent {
			lines = append(lines, "", "", bold.Render("Recent"))
		}
		lines = append(lines, o.rows(i == w.cursor, width)...)
	}
	return append(lines, "", "",
		quiet.Render("Projects are plain files you can commit."),
		quiet.Render("Secrets stay in your system keychain."))
}

// fieldScreen asks for one value: a project name or a folder. An invalid
// value shows its reason on the field row and enter does nothing until it
// passes.
type fieldScreen struct {
	title, sub, label, note string
	after                   []string
	input                   *textInput
	check                   func(value string) string
	submit                  func(m *Model, value string) (tea.Cmd, string)
	// failed is why the last submit was refused, until the value changes.
	failed     string
	enterLabel string
	back       launchScreen
}

// reason is why the value is refused, or "".
func (f *fieldScreen) reason() string {
	if f.failed != "" {
		return f.failed
	}
	if f.check != nil {
		return f.check(f.input.String())
	}
	return ""
}

// paste types text into the field.
func (f *fieldScreen) paste(text string) {
	f.input.insert(text)
	f.failed = ""
}

// view draws the field with its reason or note, then what it will do.
func (f *fieldScreen) view(m *Model, width int) []string {
	lines := []string{bold.Render(f.title), quiet.Render(clip(f.sub, width)), ""}
	const labelWidth = 16
	value := f.input.view(max(8, width-labelWidth), true)
	if r := f.reason(); r != "" {
		value = f.input.view(max(8, min(ansi.StringWidth(f.input.String())+1, width-labelWidth)), true) + "  " + badStyle.Render("✕ "+r)
	}
	lines = append(lines, accentBold.Render(pad(f.label, labelWidth))+value)
	for _, l := range wrap(f.note, max(8, width-labelWidth)) {
		lines = append(lines, strings.Repeat(" ", labelWidth)+quiet.Render(l))
	}
	if len(f.after) > 0 {
		lines = append(lines, "")
		for _, a := range f.after {
			for _, l := range wrap(a, width) {
				lines = append(lines, quiet.Render(l))
			}
		}
	}
	return lines
}

// hints dim enter while the value is refused.
func (f *fieldScreen) hints(m *Model) []string {
	tone := hintPrimary
	if f.reason() != "" {
		tone = hintPlain
	}
	return []string{m.hint("enter", f.enterLabel, tone), m.hint("esc", "back", hintPlain)}
}

// key edits the value; enter submits it once valid and esc goes back.
func (f *fieldScreen) key(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		if f.back != nil {
			m.launch = f.back
		}
	case "enter":
		if f.reason() != "" {
			return nil
		}
		cmd, failed := f.submit(m, f.input.String())
		f.failed = failed
		return cmd
	default:
		if f.input.update(msg) {
			f.failed = ""
		}
	}
	return nil
}

var projectName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// checkProjectName is why a new project's name is refused, or "".
func checkProjectName(name string) string {
	switch {
	case name == "":
		return "enter a name"
	case !projectName.MatchString(name):
		return "use letters, digits, - or _"
	}
	return ""
}

// suggestName turns a folder name into a valid project name.
func suggestName(dir string) string {
	name := strings.Trim(regexp.MustCompile(`[^A-Za-z0-9_-]+`).ReplaceAllString(filepath.Base(dir), "-"), "-")
	if name == "" {
		return "my-api"
	}
	return name
}

// showCreate asks for the new project's name. The project goes in dir;
// importing goes on to the import once it exists.
func (m *Model) showCreate(dir string, thenImport bool, back launchScreen) {
	m.launch = &fieldScreen{
		title: "Create a project", sub: "in " + homePath(dir), label: "Name",
		input: newInput(suggestName(dir), ""), note: "Letters, digits, - and _. Shown in the header and CLI.",
		after: []string{"Creates reqscope.yaml, specs/, environments/, cases/ and scenarios/ here and adds .reqscope/ to .gitignore. Nothing else changes."},
		check: checkProjectName, enterLabel: "create project", back: back,
		submit: func(m *Model, name string) (tea.Cmd, string) { return m.createProject(dir, name, thenImport), "" },
	}
}

// createProject writes the project and opens Endpoints on it.
func (m *Model) createProject(dir, name string, thenImport bool) tea.Cmd {
	if _, err := project.Init(dir, name, false); err != nil {
		m.launch = m.problemFor(dir, err, func(m *Model) tea.Cmd { return m.createProject(dir, name, thenImport) })
		return nil
	}
	cmd := m.openProject(dir)
	if m.root == "" {
		return cmd
	}
	m.switchTab(endpointsTab)
	m.ok("Created " + name)
	if thenImport {
		m.startImport("")
	}
	return cmd
}

// showOpenFolder asks which folder to open instead.
func (m *Model) showOpenFolder(start string, back launchScreen) {
	m.launch = &fieldScreen{
		title: "Open a folder", sub: "Reqscope opens the project there, or offers to create one.", label: "Folder",
		input: newInput(homePath(start), ""), enterLabel: "open", back: back,
		check: func(v string) string {
			if strings.TrimSpace(v) == "" {
				return "enter a folder"
			}
			return ""
		},
		submit: func(m *Model, v string) (tea.Cmd, string) {
			info, err := os.Stat(expandHome(strings.TrimSpace(v)))
			if err != nil || !info.IsDir() {
				return nil, "no such folder"
			}
			return m.openFolder(v), ""
		},
	}
}

// problemScreen is anything that stops a project opening: what happened,
// what to do about it, and choices with the safe one selected.
type problemScreen struct {
	launchChoices
	tone    flashKind
	title   string
	cause   string
	excerpt []string
	details string
}

// view draws the tone glyph and title, the cause, any excerpt, the
// choices and one muted line of details.
func (p *problemScreen) view(m *Model, width int) []string {
	glyph, style := "✕", badStyle
	if p.tone == flashWarn {
		glyph, style = "▲", warnStyle
	}
	lines := []string{style.Render(glyph) + " " + style.Bold(true).Render(clip(p.title, width-2)), ""}
	for _, l := range wrap(p.cause, width) {
		lines = append(lines, l)
	}
	if len(p.excerpt) > 0 {
		lines = append(lines, "")
		for _, l := range p.excerpt {
			lines = append(lines, clip(l, width))
		}
	}
	lines = append(lines, "")
	for i, o := range p.options {
		lines = append(lines, o.rows(i == p.cursor, width)...)
	}
	if p.details != "" {
		lines = append(lines, "")
		for _, l := range wrap("Details: "+p.details, width) {
			lines = append(lines, quiet.Render(l))
		}
	}
	return lines
}

// open selects the first safe option.
func (p *problemScreen) open() *problemScreen {
	for i, o := range p.options {
		if !o.destructive {
			p.cursor = i
			break
		}
	}
	return p
}

var yamlErrorLine = regexp.MustCompile(`line (\d+): (.*)`)

// problemFor explains err, met while opening or creating the project in dir,
// with a way out. retry runs the same step again.
func (m *Model) problemFor(dir string, err error, retry func(*Model) tea.Cmd) *problemScreen {
	var p *problemScreen
	differentFolder := choiceOption{label: "Open a different folder", run: func(m *Model) tea.Cmd { m.showOpenFolder(filepath.Dir(dir), p); return nil }}
	tryAgain := choiceOption{label: "Try again", run: retry}
	var held *project.WindowHeld
	var conflict *project.SaveConflict
	var broken *project.ManifestError
	var perr *project.Error
	errors.As(err, &perr)
	switch {
	case errors.As(err, &held):
		p = &problemScreen{tone: flashWarn, title: m.projectName(dir) + " is open in another window",
			cause:         "Close Reqscope there, then try again. Two windows editing one project could overwrite each other's changes. If that window crashed, Reqscope clears the lock itself.",
			details:       holderText(held, m.clock()),
			launchChoices: launchChoices{options: []choiceOption{tryAgain, differentFolder}}}
	case errors.Is(err, fs.ErrPermission):
		where := homePath(dir)
		p = &problemScreen{tone: flashErr, title: "Can't write to " + where,
			cause:         "Your user can't create files in this folder. Run chmod u+w " + where + ", or choose another folder. Nothing was written.",
			details:       folderOwner(dir),
			launchChoices: launchChoices{options: []choiceOption{{label: "Choose another folder", run: differentFolder.run}, tryAgain}}}
	case errors.As(err, &conflict):
		p = m.conflictProblem(dir, conflict, differentFolder)
	case perr != nil && perr.Code == "unsupported_format":
		if version, line, ferr := project.ManifestFormat(dir); ferr == nil && version > project.FormatVersion {
			p = &problemScreen{tone: flashWarn, title: "reqscope.yaml needs a newer Reqscope",
				cause:         fmt.Sprintf("This project uses format version %d; this Reqscope reads version %d. Upgrade Reqscope to open it. The file was not changed.", version, project.FormatVersion),
				details:       fmt.Sprintf("reqscope.yaml line %d says formatVersion: %d", line, version),
				launchChoices: launchChoices{options: []choiceOption{differentFolder, {label: "Quit", run: func(*Model) tea.Cmd { return tea.Quit }}}}}
		}
	case errors.As(err, &broken):
		p = m.brokenManifest(dir, broken.Error(), retry, differentFolder)
	}
	if p == nil {
		p = &problemScreen{tone: flashErr, title: "Can't open the project in " + homePath(dir), cause: sentence(err.Error()),
			launchChoices: launchChoices{options: []choiceOption{tryAgain, differentFolder}}}
	}
	return p.open()
}

// projectName is the project's name from its manifest, or its folder's.
func (m *Model) projectName(dir string) string {
	if b, err := os.ReadFile(filepath.Join(dir, "reqscope.yaml")); err == nil {
		var man struct {
			Name string `yaml:"name"`
		}
		if yaml.Unmarshal(b, &man) == nil && man.Name != "" {
			return man.Name
		}
	}
	return filepath.Base(dir)
}

// holderText says which process holds the project and since when, as far as
// its lock file says; a lock read mid-write says only where it is.
func holderText(held *project.WindowHeld, now time.Time) string {
	s := held.Path
	if held.PID > 0 {
		s += ", process " + strconv.Itoa(held.PID)
	}
	t := held.Since
	if t.IsZero() {
		return s
	}
	t = t.Local()
	if y, mo, d := t.Date(); y == now.Year() && mo == now.Month() && d == now.Day() {
		return s + ", since " + t.Format("15:04")
	}
	return s + ", since " + t.Format("2 Jan 15:04")
}

// folderOwner names who owns dir and its mode, which say why it can't be
// written.
func folderOwner(dir string) string {
	info, err := os.Stat(dir)
	if err != nil {
		return ""
	}
	owner := ""
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		owner = strconv.Itoa(int(st.Uid))
		if u, err := user.LookupId(owner); err == nil {
			owner = u.Username
		}
		owner = "owned by " + owner + ", "
	}
	return fmt.Sprintf("%smode %o", owner, info.Mode().Perm())
}

// conflictProblem asks what to do with a save cut short whose file has since
// changed: look at the differences, or keep the file and drop the save.
func (m *Model) conflictProblem(dir string, c *project.SaveConflict, differentFolder choiceOption) *problemScreen {
	var p *problemScreen
	closed, edited := "", ""
	if !c.Started.IsZero() {
		closed = " at " + c.Started.Local().Format("15:04")
	}
	if !c.Edited.IsZero() {
		edited = " at " + c.Edited.Local().Format("15:04")
	}
	show := choiceOption{label: "Show the differences"}
	show.run = func(m *Model) tea.Cmd {
		if len(p.excerpt) > 0 {
			p.excerpt, p.options[0].label = nil, "Show the differences"
		} else {
			p.excerpt, p.options[0].label = lineDiff(string(c.OnDisk), string(c.Pending), 12), "Hide the differences"
		}
		return nil
	}
	keep := choiceOption{label: "Keep the file on disk", destructive: true, consequence: "discards the unfinished save",
		run: func(m *Model) tea.Cmd {
			if err := project.DiscardUnfinishedSave(dir); err != nil {
				m.fail(err)
				return nil
			}
			return m.openFolder(dir)
		}}
	details := "journal .reqscope-transaction.json"
	if edited != "" {
		details += " · file edited" + edited
	}
	p = &problemScreen{tone: flashErr, title: "An unfinished save conflicts with a file",
		cause:         "Reqscope was saving " + c.Path + " when it closed" + closed + ". The file was edited outside Reqscope" + edited + ", so Reqscope won't guess which one to keep.",
		details:       details,
		launchChoices: launchChoices{options: []choiceOption{show, keep, differentFolder}}}
	return p
}

// lineDiff lists the lines removed from a (−) and added in b (+), at most
// limit of them.
func lineDiff(a, b string, limit int) []string {
	x, y := strings.Split(strings.TrimRight(a, "\n"), "\n"), strings.Split(strings.TrimRight(b, "\n"), "\n")
	lcs := make([][]int, len(x)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(y)+1)
	}
	for i := len(x) - 1; i >= 0; i-- {
		for j := len(y) - 1; j >= 0; j-- {
			if x[i] == y[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var out []string
	i, j := 0, 0
	for i < len(x) || j < len(y) {
		switch {
		case i < len(x) && j < len(y) && x[i] == y[j]:
			i, j = i+1, j+1
		case i < len(x) && (j == len(y) || lcs[i+1][j] >= lcs[i][j+1]):
			out = append(out, badStyle.Render("- "+x[i]))
			i++
		default:
			out = append(out, okStyle.Render("+ "+y[j]))
			j++
		}
	}
	if len(out) > limit {
		out = append(out[:limit], quiet.Render(fmt.Sprintf("… %d more", len(out)-limit)))
	}
	return out
}

// missingSpace matches a YAML key run into its value, as in path:specs/x.
var missingSpace = regexp.MustCompile(`^\s*(- )?[A-Za-z_][\w.-]*:[^\s:/]`)

// brokenManifest shows the line of reqscope.yaml to fix and a guess at why.
func (m *Model) brokenManifest(dir, message string, retry func(*Model) tea.Cmd, differentFolder choiceOption) *problemScreen {
	path := filepath.Join(dir, "reqscope.yaml")
	b, _ := os.ReadFile(path)
	text := string(b)
	lines := strings.Split(text, "\n")
	p := &problemScreen{tone: flashErr, title: "reqscope.yaml can't be read"}
	match := yamlErrorLine.FindStringSubmatch(message)
	line := 0
	if match != nil {
		line, _ = strconv.Atoi(match[1])
	}
	p.cause = "Reqscope can't read it: " + strings.TrimPrefix(message, "invalid JSON/YAML: ") + "."
	if match != nil {
		p.cause = sentence(strings.TrimSpace(match[2])) + "."
	}
	if line >= 1 && line <= len(lines) {
		p.title = fmt.Sprintf("reqscope.yaml has a mistake on line %d", line)
		for n := line; n >= max(1, line-2); n-- {
			if missingSpace.MatchString(lines[n-1]) {
				p.cause = fmt.Sprintf("Line %d is probably missing a space after \":\".", n)
				break
			}
		}
		for n := max(1, line-2); n <= line; n++ {
			p.excerpt = append(p.excerpt, quiet.Render(fmt.Sprintf("%3d │ ", n))+lines[n-1])
		}
		indent := len(lines[line-1]) - len(strings.TrimLeft(lines[line-1], " "))
		p.excerpt = append(p.excerpt, quiet.Render("    │ ")+strings.Repeat(" ", indent)+badStyle.Render("^ unexpected value here"))
	}
	p.options = []choiceOption{
		{label: "Open reqscope.yaml in your editor", run: func(m *Model) tea.Cmd {
			return m.openEditor(text, ".yaml", func(edited string, err error) tea.Cmd {
				if err != nil {
					m.say("The editor closed with an error; nothing changed")
					return nil
				}
				if edited != text {
					if err := project.ReplaceManifest(dir, []byte(edited)); err != nil {
						m.fail(err)
						return nil
					}
				}
				return retry(m)
			})
		}},
		{label: "Reload", run: retry},
		differentFolder,
	}
	return p
}
