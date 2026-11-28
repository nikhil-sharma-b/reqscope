package tui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

type importFlow struct {
	dir, location string
	source        *project.Specification
	input         *textInput
	choice        *choiceModal
	problem       *problemScreen
	details       []string
	warnings      []string
	job           *importJob
	approved      map[string]bool
	visited       int
}

type importJob struct {
	ctx         context.Context
	cancel      context.CancelFunc
	fetchCtx    context.Context
	cancelApply context.CancelFunc
	events      chan importEvent
	resume      chan struct{}
	visited     atomic.Int32
	title       string
}

type importEvent struct {
	job    *importJob
	origin string
	done   applyMsg
}

func (m *Model) startImport(value string) { m.openImport(m.root, value) }

func (m *Model) openImport(dir, value string) {
	m.importing = &importFlow{dir: dir, input: newInput(value, "https://api.example.com/docs/")}
}

func (f *importFlow) atEntry() bool {
	return f.job == nil && f.choice == nil && f.problem == nil
}

func (f *importFlow) reset() {
	if f.job != nil {
		f.job.cancel()
	}
	f.job, f.choice, f.problem, f.details = nil, nil, nil, nil
	f.visited, f.approved, f.warnings = 0, nil, nil
}

func (f *importFlow) cancelOption() choiceOption {
	label := "Cancel import"
	if f.source != nil {
		label = "Keep the current spec"
	}
	return choiceOption{label: label, run: func(m *Model) tea.Cmd {
		f.reset()
		if f.source != nil {
			m.importing = nil
		}
		return nil
	}}
}

func (f *importFlow) cancelWork(m *Model) tea.Cmd {
	if f.job.cancelApply != nil && f.choice == nil {
		// Keep receiving the result: a cancellation that races the commit
		// must still show success if the commit finished.
		f.job.cancelApply()
		return nil
	}
	return f.cancelOption().run(m)
}

func (f *importFlow) key(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	switch {
	case f.choice != nil:
		if msg.String() == "v" && len(f.details) > 0 {
			title := "Import notes"
			if f.source != nil {
				title = "Refresh details"
			}
			m.modal = &viewerModal{title: title, lines: f.details, width: 100}
			return nil
		}
		return f.choice.update(m, msg)
	case f.problem != nil:
		if msg.String() == "esc" {
			return f.cancelOption().run(m)
		}
		return f.problem.key(m, msg)
	case f.job != nil:
		if msg.String() == "esc" {
			return f.cancelWork(m)
		}
	default:
		switch msg.String() {
		case "esc":
			m.importing = nil
		case "tab":
			f.pickFile(m)
		case "enter":
			if f.invalid() == "" {
				return f.find(m)
			}
		default:
			f.input.update(msg)
		}
	}
	return nil
}

func importURL(value string) bool {
	lower := strings.ToLower(value)
	scheme, _, hasAuthority := strings.Cut(value, "://")
	return hasAuthority && !strings.ContainsAny(scheme, "/\\") ||
		strings.HasPrefix(lower, "http:") || strings.HasPrefix(lower, "https:")
}

func (f *importFlow) invalid() string {
	value := strings.TrimSpace(f.input.String())
	if value == "" {
		return "enter a URL or file path"
	}
	if importURL(value) {
		if err := project.ValidateSourceURL(value); err != nil {
			return err.Error()
		}
	}
	return ""
}

func (f *importFlow) filePath(value string) string {
	path := expandHome(value)
	if !filepath.IsAbs(path) {
		path = filepath.Join(f.dir, path)
	}
	return path
}

func (f *importFlow) pickFile(m *Model) {
	dir := f.dir
	if value := strings.TrimSpace(f.input.String()); value != "" && !importURL(value) {
		path := f.filePath(value)
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			dir = path
		} else if info, err := os.Stat(filepath.Dir(path)); err == nil && info.IsDir() {
			dir = filepath.Dir(path)
		}
	}
	m.modal = newFileModal(dir, func(_ *Model, path string) { f.input.set(path) })
}

func (f *importFlow) find(m *Model) tea.Cmd {
	f.location = strings.TrimSpace(f.input.String())
	if !importURL(f.location) {
		return f.read(m, nil, "")
	}
	return f.discover(m, f.location)
}

func (f *importFlow) discover(m *Model, location string) tea.Cmd {
	root := m.root
	return f.work(m, "Looking for the spec", location, false, func(opts project.SourceImportOptions) applyMsg {
		result, err := project.DiscoverImportSource(root, location, opts)
		return func(m *Model) tea.Cmd { return f.discovered(m, location, result, err) }
	})
}

func (f *importFlow) read(m *Model, candidate *project.SourceCandidate, digest string) tea.Cmd {
	root, location := m.root, f.filePath(f.location)
	if candidate != nil {
		location = candidate.Location
	}
	return f.work(m, "Reading the spec", location, false, func(opts project.SourceImportOptions) applyMsg {
		var spec project.Specification
		var err error
		if candidate != nil {
			spec, err = project.ImportSource(root, *candidate, true, "", opts)
		} else {
			spec, err = project.ImportSpecification(root, location, true)
		}
		return func(m *Model) tea.Cmd {
			switch {
			case err != nil:
				f.showProblem(err, candidate)
			case digest != "" && digest == spec.Digest:
				return f.save(m, spec, candidate)
			default:
				f.preview(m, spec, candidate, digest != "")
			}
			return nil
		}
	})
}

// The worker waits at an unapproved origin. Approval resumes the same
// discovery, preserving its visited resources and remaining limits.
func (f *importFlow) work(m *Model, title, location string, applying bool, work func(project.SourceImportOptions) applyMsg) tea.Cmd {
	ctx, cancel := context.WithCancel(context.Background())
	job := &importJob{ctx: ctx, cancel: cancel, fetchCtx: ctx, title: title, events: make(chan importEvent), resume: make(chan struct{}, 1)}
	if applying {
		job.fetchCtx, job.cancelApply = context.WithCancel(ctx)
	}
	fetchCtx := job.fetchCtx
	f.job, f.choice, f.problem, f.details = job, nil, nil, nil
	opts := m.sourceOptions(location)
	approved := maps.Clone(f.approved)
	if approved == nil {
		approved = map[string]bool{}
	}
	opts.Context = fetchCtx
	opts.OnResourceVisited = func() { job.visited.Add(1) }
	opts.OnUnapprovedOrigin = func(origin string) error {
		if !approved[origin] {
			if !job.send(importEvent{job: job, origin: origin}) {
				return fetchCtx.Err()
			}
			select {
			case <-fetchCtx.Done():
				return fetchCtx.Err()
			case <-job.resume:
				approved[origin] = true
			}
		}
		return fetchCtx.Err()
	}
	return func() tea.Msg {
		go func() { job.send(importEvent{job: job, done: work(opts)}) }()
		return job.next()
	}
}

func (j *importJob) send(event importEvent) bool {
	select {
	case j.events <- event:
		return true
	case <-j.ctx.Done():
		return false
	}
}

func (j *importJob) next() tea.Msg {
	select {
	case event := <-j.events:
		return event
	case <-j.ctx.Done():
		return nil
	}
}

func (m *Model) finishImportWork(msg importEvent) tea.Cmd {
	f := m.importing
	if f == nil || f.job != msg.job {
		return nil
	}
	if msg.origin != "" {
		if f.job.fetchCtx.Err() != nil {
			return f.job.next
		}
		f.gate(msg.origin)
		return nil
	}
	f.visited += int(f.job.visited.Load())
	f.job.cancel()
	f.job = nil
	return msg.done(m)
}

func (f *importFlow) gate(origin string) {
	title := origin + " is not approved for importing"
	notice := "Reqscope fetches only from origins you approve. Nothing is fetched until you choose."
	after := "import"
	approve, stop := "Approve and fetch", "Cancel, don't fetch"
	midway := f.visited+int(f.job.visited.Load()) > 0
	if midway {
		title = "The spec import needs " + origin
		notice = "Found while importing from " + f.location + ". Nothing more is fetched until you choose."
		approve, stop = "Approve and keep importing", "Stop the import"
	}
	cancel := f.cancelOption()
	consequence := ""
	if f.source != nil {
		consequence = "fetch from this origin"
		title = origin + " is not approved for refreshing"
		after, stop = "refresh", cancel.label
		if midway {
			title = "The refresh needs " + origin
			notice = "Found while refreshing from " + f.location + ". Nothing more is fetched until you choose."
			approve = "Approve and keep refreshing"
		}
	}
	f.choice = (&choiceModal{
		title: warnStyle.Render("▲ " + title),
		lines: []string{notice, quiet.Render("Approval is saved locally for this project after " + after + ". Stored credentials for this source may be sent.")},
		options: []choiceOption{
			{label: stop, run: cancel.run},
			{label: approve, consequence: consequence, destructive: true, run: func(*Model) tea.Cmd {
				if f.approved == nil {
					f.approved = map[string]bool{}
				}
				f.approved[origin] = true
				f.choice = nil
				f.job.resume <- struct{}{}
				return f.job.next
			}},
		},
		cancel: cancel.run,
	}).open()
}

func (f *importFlow) pasteRawURL() choiceOption {
	return choiceOption{label: "Paste the raw spec URL", run: func(*Model) tea.Cmd {
		f.reset()
		f.input.set("")
		return nil
	}}
}

func (f *importFlow) discovered(m *Model, location string, result project.SourceDiscovery, err error) tea.Cmd {
	cancel := f.cancelOption()
	if err != nil {
		f.showProblem(err, nil)
		return nil
	}
	f.warnings = result.Warnings
	read := func(m *Model, candidate *project.SourceCandidate) tea.Cmd {
		if f.source != nil {
			return f.reviewRefresh(m, "", candidate)
		}
		return f.read(m, candidate, "")
	}
	switch len(result.Candidates) {
	case 0:
		p := &problemScreen{tone: flashWarn, title: "No spec found at " + location,
			cause:         "Paste the raw JSON/YAML URL; it usually ends in openapi.json.",
			details:       fmt.Sprintf("%d resources visited, 0 OpenAPI or Swagger documents", f.visited),
			launchChoices: launchChoices{options: []choiceOption{f.pasteRawURL(), cancel}}}
		if result.NeedsJavaScript {
			p.tone = flashErr
			p.title = "This Swagger UI page builds its spec URL with JavaScript"
			p.cause = "Reqscope does not run page scripts. Copy the raw spec URL from your browser's network tab and paste it here."
		}
		if f.source != nil {
			p.cause = "No replacement spec was found. Check the raw JSON/YAML URL, usually ending in openapi.json."
			if result.NeedsJavaScript {
				p.cause = "Reqscope does not run page scripts. Check the raw spec URL in your browser's network tab."
			}
			p.options = []choiceOption{cancel}
		}
		if len(result.Resources) > 0 {
			p.excerpt = append(p.excerpt, bold.Render("Checked so far"))
			for _, resource := range result.Resources[:min(4, len(result.Resources))] {
				u, _ := url.Parse(resource)
				p.excerpt = append(p.excerpt, "│ "+u.EscapedPath()+"  "+quiet.Render(result.Checked[resource]))
			}
			if n := len(result.Resources) - 4; n > 0 {
				p.excerpt = append(p.excerpt, fmt.Sprintf("  …and %d more", n))
			}
		}
		f.problem = p.open()
	case 1:
		return read(m, &result.Candidates[0])
	default:
		u, _ := url.Parse(location)
		c := &choiceModal{title: fmt.Sprintf("Found %d specs at %s", len(result.Candidates), u.Host),
			lines:  []string{"Choose one. You can import the others later."},
			cancel: cancel.run}
		if f.source != nil {
			c.lines = []string{"Choose a spec to review for this refresh."}
		}
		if len(f.warnings) > 0 {
			c.lines = append(c.lines, warnStyle.Render("▲ Some resources could not be read."))
			f.details = f.warnings
		}
		for _, candidate := range result.Candidates {
			label := candidate.Title
			if label == "" {
				label = candidate.Name
			}
			if candidate.Name != candidate.Location && candidate.Name != label {
				label += " — " + candidate.Name
			}
			c.options = append(c.options, choiceOption{label: label, description: candidate.Location + " · " + candidate.Version,
				run: func(m *Model) tea.Cmd { return read(m, &candidate) }})
		}
		f.choice = c.open()
	}
	return nil
}

func (f *importFlow) preview(m *Model, spec project.Specification, candidate *project.SourceCandidate, changed bool) {
	info, _ := spec.Base["info"].(map[string]any)
	version := "OpenAPI " + spec.Version
	if spec.Version == "2.0" {
		version = "Swagger " + spec.Version
	}
	summary, details := importNotes(spec.Diagnostics)
	if len(f.warnings) > 0 {
		summary = append(summary, warnStyle.Render("▲ Some discovery resources could not be read."))
		details = append(details, "", bold.Render("Discovery warnings"))
		for _, warning := range f.warnings {
			details = append(details, warnStyle.Render(warning))
		}
	}
	f.details = details
	lines := []string{quiet.Render(version + " · " + spec.Location), "",
		bold.Render(fmt.Sprintf("%d operation%s, %d schema%s", len(spec.Endpoints), plural(len(spec.Endpoints), "", "s"),
			len(spec.Schemas), plural(len(spec.Schemas), "", "s"))), "", bold.Render("Diagnostics")}
	lines = append(lines, summary...)
	if changed {
		lines = append(lines, warnStyle.Render("The source changed since the preview. Review it again."))
	}
	label, description := "Import", "Writes the specification and updates reqscope.yaml."
	if m.root == "" {
		label = "Import and set up the project"
		description = "Creates the project " + suggestName(f.dir) + " with this specification."
	}
	cancel := func(*Model) tea.Cmd { f.reset(); return nil }
	f.choice = (&choiceModal{title: fmt.Sprintf("%s %s", info["title"], info["version"]), lines: lines, escLabel: "back",
		options: []choiceOption{
			{label: label, description: description, run: func(m *Model) tea.Cmd { return f.read(m, candidate, spec.Digest) }},
			{label: "Cancel", run: cancel},
		}, cancel: cancel}).open()
}

func (f *importFlow) showProblem(err error, candidate *project.SourceCandidate) {
	detail := sentence(err.Error())
	var failure *project.Error
	errors.As(err, &failure)
	p := &problemScreen{title: "Could not import the spec", cause: detail}
	cancel := f.cancelOption()
	retry := choiceOption{label: "Try again", run: func(m *Model) tea.Cmd {
		if f.source != nil {
			return f.reviewRefresh(m, "", nil)
		}
		if candidate != nil {
			return f.read(m, candidate, "")
		}
		return f.find(m)
	}}
	p.options = []choiceOption{cancel, retry}
	if failure != nil {
		switch failure.ImportIssue {
		case project.ImportLimit:
			p.title = "Import stopped: too many resources"
			p.cause = "Use the raw spec URL to skip Swagger UI discovery, or reduce the number of references."
			p.details = fmt.Sprintf("%s · %d resources visited", detail, f.visited)
			if importURL(f.location) {
				p.options = []choiceOption{f.pasteRawURL(), cancel}
			}
		case project.ImportCycle:
			p.title = "The spec's references form a loop"
			p.cause = "Fix the cyclic $ref in the spec, then try again."
			p.details = detail
		case project.ImportMissingReference:
			p.title = "A reference is missing from the spec"
			p.cause = "Add the missing document or pointer, or fix the $ref, then try again."
			p.details = detail
		case project.ImportSize:
			p.title = "The spec is too large"
			p.cause = "The limit is 10 MiB across imported documents. Try a smaller spec or split it by tag."
			p.details = detail
		}
	}
	if f.source != nil {
		if p.title == "Could not import the spec" {
			p.title = "Could not refresh the spec"
		}
		p.options = []choiceOption{cancel, retry}
	} else if importURL(f.location) && (failure == nil || failure.ImportIssue != project.ImportLimit) {
		p.options = append(p.options, f.pasteRawURL())
	} else if failure != nil && failure.ImportIssue == project.ImportSize {
		p.options[1] = choiceOption{label: "Choose another file", run: func(m *Model) tea.Cmd {
			f.reset()
			f.pickFile(m)
			return nil
		}}
	}
	f.problem = p.open()
}

func (f *importFlow) save(m *Model, spec project.Specification, candidate *project.SourceCandidate) tea.Cmd {
	name := ""
	if m.root == "" {
		name = suggestName(f.dir)
	}
	if _, err := project.SaveImportedSpecification(f.dir, name, spec); err != nil {
		f.showProblem(err, candidate)
		return nil
	}
	approvalErr := project.ApproveSourceOrigins(f.dir, slices.Sorted(maps.Keys(f.approved)))
	m.importing = nil
	var cmd tea.Cmd
	if m.root == "" {
		cmd = m.openProject(f.dir)
		if m.root == "" {
			return cmd
		}
	} else {
		m.sync()
	}
	m.goToPlace(endpointsPlace)
	m.schemas = false
	m.lists[endpointsPlace] = listState{}
	m.skipHeader(1)
	from := filepath.Base(spec.Location)
	if candidate != nil {
		u, _ := url.Parse(spec.Location)
		from = u.Host
	}
	message := fmt.Sprintf("Imported %d operation%s from %s", len(spec.Endpoints), plural(len(spec.Endpoints), "", "s"), from)
	if approvalErr != nil {
		m.warn(message + "; could not save origin approvals")
	} else {
		m.ok(message)
	}
	return cmd
}

// singleColumn is where single-column screens place their content at the
// reference width (Shell: column 30, no border). Wider terminals centre it.
const singleColumn = 30

func (f *importFlow) view(m *Model, width, height int) []string {
	var header []string
	if m.root != "" {
		header = m.header(width)
	}
	mainHeight := height - len(header) - 1
	const columnWidth = 62
	// Single-column screens start at column 30 at the reference width,
	// centred on anything wider, five rows under the header, and at column
	// 2 below the split width.
	x, top := max(singleColumn, (width-columnWidth)/2), max(0, mainHeight/4)
	if len(header) > 0 {
		top = 5
	}
	if width < splitWidth {
		x = 2
		top = max(0, mainHeight/5)
	}
	w := min(columnWidth, width-x-2)
	var lines, hints []string
	switch {
	case f.choice != nil:
		// The choice's selection fill reaches one cell left of the column.
		f.choice.bleed = true
		title, body, keys := f.choice.content(m, w+1, max(1, mainHeight-2))
		lines, hints = append([]string{" " + bold.Render(title)}, body...), keys
		x--
		if len(f.details) > 0 {
			hints = append(hints, hint("v", "details"))
		}
	case f.problem != nil:
		lines = f.problem.view(m, w)
		hints = []string{hint("enter", "choose"), hint("↑↓", "move"), hint("esc", "back")}
	case f.job != nil:
		lines = []string{bold.Render(f.job.title), quiet.Render("at " + f.location), ""}
		if importURL(f.location) {
			lines = append(lines, wrap("Reading the source and the files it points to. Only approved origins are fetched; a new one asks first.", w)...)
		}
		hints = []string{hint("esc", "cancel")}
	default:
		lines, hints = f.entry(m, w)
	}
	top = min(top, max(0, mainHeight-len(lines)))
	body := make([]string, top, top+len(lines))
	for _, line := range lines {
		body = append(body, strings.Repeat(" ", x)+clip(line, width-x))
	}
	status, visited := "", f.visited
	if f.job != nil {
		visited += int(f.job.visited.Load())
		if f.choice == nil {
			status = accent.Render(spinnerFrames[m.spinFrame%len(spinnerFrames)]) + " "
		}
	}
	if importURL(f.location) && !f.atEntry() && (f.choice == nil || visited > 0) {
		status += fmt.Sprintf("%d resource%s visited", visited, plural(visited, "", "s"))
	}
	return append(append(header, block(body, width, mainHeight)...), composeBarMessage(hints, nil, width, status))
}

func (f *importFlow) entry(m *Model, width int) ([]string, []string) {
	const labelWidth = 17
	valueWidth := width - labelWidth
	lines := []string{bold.Render("Import an API spec"), quiet.Render("into " + middle(homePath(f.dir), width-5)), ""}
	tone := hintPrimary
	value := f.input.view(valueWidth, true)
	if reason := f.invalid(); reason != "" {
		tone = hintPlain
		if f.input.String() != "" {
			reason = clip("✕ "+reason, valueWidth-10)
			value = f.input.view(max(8, valueWidth-ansi.StringWidth(reason)-2), true) + "  " + badStyle.Render(reason)
		}
	}
	lines = append(lines, accentBold.Render(pad("URL or file", labelWidth))+value,
		strings.Repeat(" ", labelWidth)+quiet.Render("Swagger UI page, OpenAPI URL or a file path."), "",
		quiet.Render("Nothing is fetched until you press enter."),
		quiet.Render("Fetching asks first if the origin is new."))
	return lines, []string{m.hint("enter", "find spec", tone), hint("tab", "choose a file"), hint("esc", "back")}
}
