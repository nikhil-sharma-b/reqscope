package tui

import (
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

func (m *Model) historyHints() []string {
	l := m.lists[historyPlace]
	if l.filtering || l.query() != "" {
		hints := []string{}
		if m.listLen() > 0 {
			hints = append(hints, hint(m.keyName(actOpen), m.openLabel()), hint("↑↓", "move"))
		}
		return append(hints, hint("esc", "clear"))
	}
	if len(m.history) == 0 {
		return []string{hint(m.keyName(actGoEndpoints), "Endpoints")}
	}
	if len(m.marked) == 2 {
		return []string{hint(m.keyName(actOpen), "compare"), hint(m.keyName(actCompare), "unmark"), hint("esc", "clear marks")}
	}
	return []string{m.hint(m.keyName(actOpen), "open run", hintPrimary), m.hint(m.keyName(actCompare), "mark", hintPlain),
		m.hint(m.keyName(actFilter), "find", hintPlain), m.hint(m.keyName(actPalette), "actions", hintPlain)}
}

func (m *Model) runTitle(r project.Run) string {
	if r.ScenarioID != "" {
		return m.scenarioName(r.ScenarioID)
	}
	method, path := runRoute(r)
	return method + " " + path
}

func (m *Model) runMetadata(r project.Run) string {
	status := r.Outcome
	if r.Response.Status != 0 {
		status = strconv.Itoa(r.Response.Status)
	}
	return status + " · " + m.envName(r.Environment) + " · " + runTime(r.StartedAt, m.clock())
}

// historyView is History as a single column without a border (H1): the
// title and count, the find when there is one, the runs, then a note on
// what enter and space do.
func (m *Model) historyView(width, height int) []string {
	l := &m.lists[historyPlace]
	src := m.historySource()
	lines := []string{"", "  " + accentBold.Render("History") + " " + quiet.Render(m.paneCount())}
	finding := l.filtering || l.query() != ""
	if finding {
		lines = append(lines, " "+m.listHeading(width-1, src))
	}
	lines = append(lines, "")
	if src.n == 0 && !finding {
		// H2: one centred message pointing to Endpoints.
		top := max(0, (height-3)/2-2)
		left := strings.Repeat(" ", max(2, (width-56)/2))
		out := block(nil, width, top)
		for _, line := range src.empty {
			out = append(out, left+line)
		}
		return out
	}
	if src.n == 0 {
		for _, line := range src.empty {
			lines = append(lines, "  "+line)
		}
		return lines
	}
	note := quiet.Render(clip(m.historyListNote(), width-2))
	rows := max(1, height-len(lines)-2)
	body := m.listRows(src, width-2, min(rows, src.n), true)
	for _, line := range body {
		lines = append(lines, " "+line)
	}
	return append(lines, "", "  "+note)
}

func (m *Model) runActions(r project.Run, back modal) modal {
	label := "Pin"
	if r.Pinned {
		label = "Unpin"
	}
	c := &choiceModal{title: m.runTitle(r), lines: []string{quiet.Render(m.runMetadata(r))}, back: back, other: searchCommands}
	if r.ScenarioID == "" {
		c.options = append(c.options, choiceOption{label: "Reopen as request", run: func(m *Model) tea.Cmd {
			m.reopenRun(r)
			return nil
		}})
	}
	c.options = append(c.options,
		choiceOption{label: label, run: func(m *Model) tea.Cmd {
			m.pinRun(r)
			// Rebuild the open evidence viewer so its next actions reflect the pin.
			if back != nil && m.flash.kind != flashErr {
				m.viewRun(r)
			}
			return nil
		}},
		choiceOption{label: "Delete…", run: func(m *Model) tea.Cmd {
			m.deleteRun(r)
			return nil
		}})
	return c.open()
}

func (m *Model) pinRun(r project.Run) {
	change, notice := "pin", "Pinned"
	if r.Pinned {
		change, notice = "unpin", "Unpinned"
	}
	if err := project.ChangeRun(m.root, r.ID, change, ""); err != nil {
		m.fail(err)
		return
	}
	if !r.Pinned {
		m.lists[historyPlace].cursor, m.lists[historyPlace].offset = 0, 0
	}
	m.loadHistory()
	m.ok(notice)
}

func (m *Model) deleteRun(r project.Run) {
	evidence := "its sanitized request, response and check results"
	if r.ScenarioID != "" {
		evidence = "its stored scenario report"
	}
	if r.Pinned {
		evidence += " and pin"
	}
	m.modal = (&choiceModal{title: "Delete this run?", back: m.modal,
		lines: []string{"This removes:", "  " + m.runTitle(r) + " · " + m.runMetadata(r),
			"  " + evidence, quiet.Render("Saved requests and scenarios are not changed.")},
		options: []choiceOption{
			{label: "Keep run"},
			{label: "Delete run", consequence: "can't be undone", destructive: true, run: func(m *Model) tea.Cmd {
				if err := project.ChangeRun(m.root, r.ID, "delete-confirmed", ""); err != nil {
					m.fail(err)
					return nil
				}
				m.modal = nil
				m.loadHistory()
				m.ok("Run deleted")
				return nil
			}},
		},
	}).open()
}

func (m *Model) reopenRun(r project.Run) {
	full, err := project.GetRun(m.root, r.ID)
	if err != nil {
		m.fail(err)
		return
	}
	request, omitted, err := full.ReopenDraft(m.root)
	if err != nil {
		m.fail(err)
		return
	}
	if request.Module == "" {
		if choices := m.moduleChoices(); len(choices) == 1 {
			request.Module = choices[0]
		}
	}
	e := m.data.endpoints[request.EndpointID]
	if e == nil {
		request.EndpointID = ""
	}
	m.scratchN++
	d := newDraft("new:"+strconv.Itoa(m.scratchN), request)
	d.label = m.runTitle(full)
	d.fromHistory = "from the run of " + runTime(r.StartedAt, m.clock()) + " in History"
	if e != nil {
		contract, guided := project.EndpointDraft(*e)
		d.guided, d.contractType = guided, contract.ContentType
	}
	m.drafts[d.key] = d
	m.modal = nil
	m.goToPlace(endpointsPlace)
	m.show(d)
	if omitted {
		m.say("Reopened from History. Re-enter inputs that could not be restored.")
	} else {
		m.say("Reopened from History. Hidden values come from " + m.activeEnvName() + ", not the run.")
	}
}
