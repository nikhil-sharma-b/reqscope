package tui

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

// scenarioProgressMsg carries one step's new state from a running scenario.
type scenarioProgressMsg struct{ progress project.ScenarioProgress }

// scenarioRun is a scenario on screen: running (P11), stopping (P15), or
// finished with its summary (P12, P13, P15).
type scenarioRun struct {
	scenario project.ScenarioResource
	env      string
	steps    []runStep
	stop     atomic.Bool
	stopping bool
	started  time.Time
	elapsed  time.Duration
	done     bool
	report   project.ScenarioReport
	err      error
}

// runStep is one step's row: what it sends and where it has got to.
type runStep struct {
	id, method, path, name string
	state                  string
	status                 int
	durationMS             int64
}

// again says where to run the scenario from: a step, reusing the values
// earlier steps passed last time, or the start when nil.
type again struct {
	from  string
	reuse map[string]map[string]string
}

// runScenario checks that protected logins are approved (P10), then runs
// the scenario on its own goroutine. Before each production send it pauses
// and hands the decision back to the person through a message.
func (m *Model) runScenario(s project.ScenarioResource, from *again) tea.Cmd {
	if m.busy != nil {
		m.say("Wait for the running request, or press esc to cancel it")
		return nil
	}
	if m.data.activeEnv == "" {
		m.modal = m.envPicker("Choose where the scenario sends requests, then press " + m.keyName(actRunScenario) + " again.")
		return nil
	}
	if approved, err := project.ScenarioLoginsApproved(m.root, m.data.activeEnv, s.ID); err != nil {
		m.fail(err)
		return nil
	} else if !approved {
		m.approveLogins(s, func(m *Model) tea.Cmd { return m.runScenario(s, from) })
		return nil
	}
	snapshot, err := project.SnapshotScenario(m.root, s.ID)
	if err != nil {
		m.fail(err)
		return nil
	}
	// Rows follow the snapshot that runs, so progress lines up by position.
	run := &scenarioRun{scenario: snapshot.Scenario(), env: m.activeEnvName(), started: time.Now()}
	for _, step := range run.scenario.Steps {
		row := runStep{id: step.ID, state: "waiting"}
		if c, ok := m.caseByID(step.CaseID); ok {
			row.method, row.path = m.caseRoute(c.Request)
			row.name = c.Name
		}
		run.steps = append(run.steps, row)
	}
	opts := project.ScenarioOptions{SendOptions: project.SendOptions{Interactive: true, Credentials: m.credentials}, Stop: run.stop.Load}
	if from != nil {
		opts.From, opts.Reuse = from.from, from.reuse
	}
	ctx, cancel := context.WithCancel(context.Background())
	events := make(chan tea.Msg, 1)
	approvals := make(chan scenarioApproval, 1)
	m.scenarioEvents, m.scenarioApprovals, m.scenario = events, approvals, run
	m.busy = &busy{label: "Running " + s.Name + "…", cancel: cancel}
	m.modal = &scenarioRunModal{run: run}
	opts.Progress = func(p project.ScenarioProgress) {
		select {
		case events <- scenarioProgressMsg{p}:
		case <-ctx.Done():
		}
	}
	opts.Confirm = func(ctx context.Context, p project.PreparedRequest) (string, error) {
		select {
		case events <- scenarioPromptMsg{p}:
		case <-ctx.Done():
			return "", project.Fail("cancelled", "scenario cancelled")
		}
		select {
		case a := <-approvals:
			return a.fingerprint, a.err
		case <-ctx.Done():
			return "", project.Fail("cancelled", "scenario cancelled")
		}
	}
	root, env := m.root, m.data.activeEnv
	return func() tea.Msg {
		go func() {
			report, err := snapshot.Run(ctx, root, env, opts)
			events <- scenarioFinishedMsg{report, err}
		}()
		return <-events
	}
}

// approveLogins asks, as a blocking Notice over a Choice list with Cancel
// selected, to let the scenario's login steps pass protected values on
// (P10). Approval lasts for this scenario and is asked again if a step
// changes. then runs once approved.
func (m *Model) approveLogins(s project.ScenarioResource, then func(m *Model) tea.Cmd) {
	if m.data.activeEnv == "" {
		m.say("Choose an environment first (" + m.keyName(actEnvironment) + ")")
		return
	}
	review, err := project.ReviewScenarioExtractions(m.root, m.data.activeEnv, s.ID)
	if err != nil {
		m.fail(err)
		return
	}
	env := m.envName(review.Access.EnvironmentID)
	var lines, numbers, hosts []string
	for i, step := range review.Scenario.Steps {
		if len(step.SecretExtracts) == 0 {
			continue
		}
		numbers = append(numbers, fmt.Sprint(i+1))
		summary := fmt.Sprintf("Step %d", i+1)
		if i < len(review.Cases) {
			c := review.Cases[i]
			method, path := m.caseRoute(c.Request)
			summary += " · " + method + " " + path + " · " + c.Name
		}
		lines = append(lines, quiet.Render(summary), "")
		for _, name := range sortedKeys(step.SecretExtracts) {
			x := step.SecretExtracts[name]
			lines = append(lines, quiet.Render("Credential   ")+"••••••••", quiet.Render("             "+name+" from the login response at "+x.Pointer))
			for _, dest := range x.Destinations {
				lines = append(lines, quiet.Render("Destination  ")+dest.Destination)
				if u, err := url.Parse(dest.Destination); err == nil && u.Host != "" && !slices.Contains(hosts, u.Host) {
					h := u.Host
					hosts = append(hosts, h)
				}
			}
		}
		lines = append(lines, "")
	}
	which := "Step " + strings.Join(numbers, ", ")
	if len(numbers) > 1 {
		which = "Steps " + strings.Join(numbers, ", ")
	}
	lines = append(lines, warnStyle.Render("▲ ")+bold.Render(which+" log"+plural(len(numbers), "s", "")+" in to "+env),
		"It sends the protected value from the login response to "+strings.Join(hosts, ", ")+". Nothing is sent until you choose.")
	m.modal = (&choiceModal{title: s.Name, lines: lines, options: []choiceOption{
		{label: "Cancel, don't approve"},
		{label: "Approve " + strings.ToLower(which[:1]) + which[1:] + " for this scenario", description: "asked again if the step changes", run: func(m *Model) tea.Cmd {
			if err := project.ApproveScenarioExtractions(m.root, m.data.activeEnv, s.ID, review.Fingerprint); err != nil {
				m.fail(err)
				return nil
			}
			m.ok("Approved for “" + s.Name + "” in " + env)
			if then != nil {
				return then(m)
			}
			return nil
		}},
	}}).open()
}

func (m *Model) awaitScenario() tea.Cmd {
	events := m.scenarioEvents
	return func() tea.Msg { return <-events }
}

// scenarioProgress moves a step's row on and waits for the next event.
func (m *Model) scenarioProgress(msg scenarioProgressMsg) tea.Cmd {
	if run := m.scenario; run != nil && msg.progress.Index < len(run.steps) {
		row := &run.steps[msg.progress.Index]
		row.state, row.status, row.durationMS = msg.progress.State, msg.progress.Status, msg.progress.DurationMS
	}
	return m.awaitScenario()
}

// confirmScenarioSend pauses before a production step with the 07 gates: y
// for a read (G1), the environment's name typed for a write (G5, G6). esc
// stops the run.
func (m *Model) confirmScenarioSend(p project.PreparedRequest) tea.Cmd {
	approvals := m.scenarioApprovals
	m.scenarioPaused = true
	runModal := m.modal
	path := p.URL
	if u, err := url.Parse(p.URL); err == nil && u.Path != "" {
		path = u.Path
	}
	g := m.productionGate("scenario", path, p, func(m *Model) tea.Cmd {
		m.scenarioPaused = false
		if _, ok := runModal.(*scenarioRunModal); ok {
			m.modal = runModal
		}
		approvals <- scenarioApproval{fingerprint: p.Fingerprint}
		return m.awaitScenario()
	}, func(m *Model) tea.Cmd { return m.cancelBusy() })
	m.modal = g.modal
	return nil
}

func (m *Model) finishScenario(msg scenarioFinishedMsg) {
	if m.busy != nil && m.busy.cancel != nil {
		m.busy.cancel()
	}
	m.busy = nil
	m.refreshCaseRuns()
	m.scenarioEvents, m.scenarioApprovals, m.scenarioPaused = nil, nil, false
	run := m.scenario
	if run == nil {
		run = &scenarioRun{scenario: project.ScenarioResource{Scenario: project.Scenario{ID: msg.report.ScenarioID, Name: m.scenarioName(msg.report.ScenarioID)}}}
	}
	run.done, run.report, run.err, run.elapsed = true, msg.report, msg.err, time.Since(run.started)
	// The report is final: it names every step, including those never reached.
	for i, step := range msg.report.Steps {
		if i < len(run.steps) {
			row := &run.steps[i]
			row.state, row.status, row.durationMS = step.Outcome, step.Exchange.Status, step.Exchange.DurationMS
		}
	}
	m.modal = &scenarioRunModal{run: run}
	switch {
	case run.cancelled():
		m.say("▲ Cancelled")
	case run.passed():
		m.ok(fmt.Sprintf("%d of %d passed", len(run.steps), len(run.steps)))
	case run.failedAt() >= 0:
		m.fail(fmt.Errorf("step %d failed", run.failedAt()+1))
	case msg.err != nil:
		m.fail(msg.err)
	default:
		m.fail(errors.New("scenario failed"))
	}
}

func (r *scenarioRun) passed() bool { return r.done && r.err == nil && r.report.Successful }

func (r *scenarioRun) cancelled() bool {
	var pe *project.Error
	return errors.As(r.err, &pe) && pe.Code == "cancelled"
}

// failedAt is the first failed step's index, or -1.
func (r *scenarioRun) failedAt() int {
	for i, step := range r.report.Steps {
		if step.Outcome == "failed" {
			return i
		}
	}
	return -1
}

// count tallies the finished rows by state.
func (r *scenarioRun) count() map[string]int {
	n := map[string]int{}
	for _, row := range r.steps {
		n[row.state]++
	}
	return n
}

// scenarioRunModal shows a run as it goes and its summary once done.
type scenarioRunModal struct {
	run    *scenarioRun
	scroll int
	pos    string
}

func (s *scenarioRunModal) preferredWidth() int { return 100 }
func (s *scenarioRunModal) scrollNote() string  { return s.pos }

// update: while running, esc stops after the current step and a second esc
// stops now. Once done, s runs again and enter opens the steps, or after a
// failure, offers where to run again from (P14).
func (s *scenarioRunModal) update(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	run := s.run
	key := msg.String()
	switch key {
	case "j", "down":
		s.scroll++
		return nil
	case "k", "up":
		s.scroll = max(0, s.scroll-1)
		return nil
	}
	if !run.done {
		if key != "esc" {
			return nil
		}
		if run.stopping {
			return m.cancelBusy()
		}
		run.stopping = true
		run.stop.Store(true)
		m.say("Stopping after the current step")
		return nil
	}
	switch key {
	case "esc", "q":
		m.modal = nil
	case "s", "enter":
		if run.failedAt() > 0 && len(run.report.Values) > 0 {
			m.runAgain(run)
			return nil
		}
		if key == "enter" && run.failedAt() < 0 {
			v := m.reportViewer(run.scenario.Name, run.report).(*viewerModal)
			v.back = s
			m.modal = v
			return nil
		}
		m.modal = nil
		return m.runScenario(run.scenario, nil)
	}
	return nil
}

// runAgain asks where to run again from (P14): the failed step, reusing the
// values earlier steps passed, is selected; all steps sends them again.
func (m *Model) runAgain(run *scenarioRun) {
	failed := run.failedAt()
	var reused []string
	for _, values := range run.report.Values {
		reused = append(reused, sortedKeys(values)...)
	}
	fromTag := ""
	if len(reused) > 0 {
		fromTag = " — reuses " + strings.Join(reused, ", ")
	}
	sends := "step 1 again"
	if failed > 1 {
		sends = fmt.Sprintf("steps 1–%d again", failed)
	}
	s, from := run.scenario, &again{from: run.report.Steps[failed].ID, reuse: run.report.Values}
	m.modal = (&choiceModal{title: "Run " + s.Name + " again", enterLabel: "run", back: m.modal,
		lines: []string{fmt.Sprintf("Step %d failed last time.", failed+1)},
		options: []choiceOption{
			{label: fmt.Sprintf("From step %d", failed+1), tag: fromTag, run: func(m *Model) tea.Cmd { m.modal = nil; return m.runScenario(s, from) }},
			{label: "All steps", tag: " — sends " + sends, run: func(m *Model) tea.Cmd { m.modal = nil; return m.runScenario(s, nil) }},
		}}).open()
}

func (s *scenarioRunModal) content(m *Model, width, height int) (string, []string, []string) {
	run := s.run
	var head []string
	var hints []string
	n := run.count()
	switch {
	case !run.done:
		at := 0
		for i, row := range run.steps {
			if row.state != "waiting" {
				at = i + 1
			}
		}
		head = append(head, bold.Render("Running "+run.scenario.Name),
			quiet.Render(fmt.Sprintf("step %d of %d · %s", max(1, at), len(run.steps), run.env)))
		if run.stopping {
			head = append(head, warnStyle.Render("Stopping after the current step. Nothing else is sent. esc again stops now."))
			hints = []string{hint("esc", "stop now")}
		} else {
			head = append(head, quiet.Render("esc stops after the current step. Nothing else is sent."))
			hints = []string{hint("esc", "cancel")}
		}
	case run.cancelled():
		sent := n["passed"] + n["failed"]
		at := sent + 1
		for i, row := range run.steps {
			if row.state == "failed" || row.state == "passed" {
				at = i + 1
			}
		}
		head = append(head, warnStyle.Bold(true).Render(fmt.Sprintf("▲ %s cancelled at step %d", run.scenario.Name, min(at, len(run.steps)))),
			quiet.Render(fmt.Sprintf("%d sent · %d not sent · %s · just now", sent, n["skipped"], run.env)),
			"Steps already sent are not undone.")
		hints = []string{hint("s", "run again"), hint("enter", "open steps"), hint("esc", "back")}
	case run.passed():
		head = append(head, okStyle.Bold(true).Render("✓ "+run.scenario.Name+" passed"),
			quiet.Render(fmt.Sprintf("%d step%s · %d ms · %s · just now", len(run.steps), plural(len(run.steps), "", "s"), run.elapsed.Milliseconds(), run.env)))
		hints = []string{hint("enter", "open steps"), hint("s", "run again"), hint("esc", "back")}
	default:
		failed := run.failedAt()
		title := "✕ " + run.scenario.Name + " failed"
		if failed >= 0 {
			title += fmt.Sprintf(" at step %d", failed+1)
		}
		parts := []string{fmt.Sprintf("%d passed", n["passed"]), fmt.Sprintf("%d failed", n["failed"])}
		if n["skipped"] > 0 {
			parts = append(parts, fmt.Sprintf("%d skipped", n["skipped"]))
		}
		if n["reused"] > 0 {
			parts = append(parts, fmt.Sprintf("%d reused", n["reused"]))
		}
		head = append(head, badStyle.Bold(true).Render(title), quiet.Render(strings.Join(parts, " · ")+" · "+run.env+" · just now"))
		if failed < 0 && run.err != nil {
			head = append(head, badStyle.Render(sentence(run.err.Error())))
		}
		if failed >= 0 && n["skipped"] > 0 && !run.scenario.ContinueOnFailure {
			head = append(head, quiet.Render("Steps after a failure are skipped so they don't act on bad data."))
		}
		if failed > 0 && len(run.report.Values) > 0 {
			hints = []string{hint("enter", "run again…"), hint("esc", "back")}
		} else {
			hints = []string{hint("s", "run again"), hint("esc", "back")}
		}
	}
	body := append([]string{}, head...)
	body = append(body, "")
	for i, row := range run.steps {
		body = append(body, s.stepRow(i, row, width))
	}
	if f := run.failedAt(); run.done && f >= 0 {
		body = append(body, "")
		body = append(body, failureLines(run.report.Steps[f])...)
	}
	for i := range body {
		body[i] = strings.Join(wrapStyled(body[i], width), "\n")
	}
	body = strings.Split(strings.Join(body, "\n"), "\n")
	body = scrollLines(body, &s.scroll, height, &s.pos)
	return run.scenario.Name, body, hints
}

// stepRow draws one step: its mark and number, what it sends, and its state.
func (s *scenarioRunModal) stepRow(i int, r runStep, width int) string {
	mark, style := " ", quiet
	state := r.state
	switch r.state {
	case "passed":
		mark, style = "✓", okStyle
	case "failed":
		mark, style = "✕", badStyle
	case "skipped":
		mark = "–"
		if s.run.cancelled() {
			mark, state = " ", "not sent"
		}
	case "sending":
		mark, style, state = "●", accent, "sending…"
	case "reused":
		mark, state = "↺", "reused from the last run"
	}
	if r.status != 0 {
		state = fmt.Sprintf("%d · %d ms", r.status, r.durationMS)
		if s.run.cancelled() && s.run.stopping && r.state == "passed" && i == s.lastSent() {
			state = fmt.Sprintf("%d · sent before the stop", r.status)
		}
	}
	method := r.method
	if method == "" {
		method = "?"
	}
	spans := []span{sp(mark+" ", style), sp(pad(fmt.Sprint(i+1), 3), quiet), sp(pad(method, 7), methodStyle(method)),
		plain(pad(r.path, 30) + " "), sp(pad(r.name, 24), quiet), plain(" "), sp(state, style)}
	return row(spans, width, false)
}

// lastSent is the index of the last step that was sent.
func (s *scenarioRunModal) lastSent() int {
	last := -1
	for i, row := range s.run.steps {
		if row.state == "passed" || row.state == "failed" {
			last = i
		}
	}
	return last
}

// failureLines explain a failed step: expected against actual for each
// failed check, or why it could not run.
func failureLines(step project.ScenarioStepReport) []string {
	var lines []string
	for _, c := range step.Exchange.Checks {
		if c.Outcome != "failed" {
			continue
		}
		expected, actual := c.Expected, c.Actual
		if expected == "" {
			expected = c.Kind
		}
		if actual == "" {
			actual = c.Message
		}
		lines = append(lines, quiet.Render("Expected  ")+expected, quiet.Render("Actual    ")+badStyle.Render(actual))
	}
	if len(lines) == 0 && step.Error != nil {
		lines = append(lines, badStyle.Render(sentence(step.Error.Message)))
	}
	if step.Exchange.Destination != "" {
		lines = append(lines, quiet.Render("Sent      ")+step.Exchange.Method+" "+step.Exchange.Destination)
	}
	return lines
}
