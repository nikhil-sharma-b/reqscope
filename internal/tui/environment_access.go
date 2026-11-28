package tui

import (
	"net/url"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

func (m *Model) openAccessManager() {
	imports, cli, err := project.InspectApprovals(m.root)
	if err != nil {
		m.fail(err)
		return
	}
	envs := m.environments()
	menu := &choiceModal{
		title: "Origins and CLI access",
		lines: []string{
			"Request origins allow interactive sends in one environment. Import origins allow fetching specs for this project on this machine.",
			"CLI grants are local and cover only an environment's configured API origins. Production runs still require --confirm.",
		},
		enterLabel: "manage", escLabel: "back",
	}
	menu.options = append(menu.options, choiceOption{label: "Approve an origin…", run: func(m *Model) tea.Cmd {
		m.modal = m.originApprovalForm(envs, menu)
		return nil
	}})
	for _, origin := range imports {
		menu.options = append(menu.options, choiceOption{label: origin, tag: " — imports", run: func(m *Model) tea.Cmd {
			m.revokeApproval(menu, origin, "Imports will need approval again unless covered by a CLI grant.", func() error {
				return project.RevokeSourceOrigin(m.root, origin)
			})
			return nil
		}})
	}
	for _, e := range envs {
		for _, origin := range e.ApprovedOrigins {
			menu.options = append(menu.options, choiceOption{label: origin, description: "Requests · " + e.Name, run: func(m *Model) tea.Cmd {
				effect := "Requests to this origin in " + e.Name + " will ask again unless a base URL already allows it."
				m.revokeApproval(menu, origin+" · "+e.Name, effect, func() error {
					return project.RevokeOrigin(m.root, e.ID, origin)
				})
				return nil
			}})
		}
	}
	for i, e := range envs {
		granted := cli[e.ID]
		status := "not allowed"
		if granted {
			status = "allowed"
		}
		menu.options = append(menu.options, choiceOption{label: "CLI · " + e.Name, tag: " — " + status, gap: i == 0, run: func(m *Model) tea.Cmd {
			if granted {
				m.revokeApproval(menu, "CLI access for "+e.Name, "CLI runs using this environment will be blocked until access is approved again.", func() error {
					return project.RevokeAccess(m.root, e.ID)
				})
			} else {
				m.authorize(e, menu)
			}
			return nil
		}})
	}
	m.modal = menu.open()
}

func (m *Model) originApprovalForm(envs []project.Resource, back modal) *formModal {
	scope := &formField{label: "Scope", choices: []string{""}, names: []string{"Imports · this project"}, cycle: true}
	for _, e := range envs {
		scope.choices = append(scope.choices, e.ID)
		scope.names = append(scope.names, "Requests · "+e.Name)
		if e.ID == m.data.activeEnv {
			scope.choice = len(scope.choices) - 1
		}
	}
	address := &formField{label: "Origin", input: newInput("", "https://api.example.com")}
	form := &formModal{title: "Approve an origin", label: "review",
		note:   []string{"Enter a scheme, host and optional port."},
		fields: []*formField{scope, address},
		cancel: func(m *Model) tea.Cmd { m.modal = back; return nil }}
	form.submit = func(m *Model, f *formModal) (tea.Cmd, error) {
		raw := strings.TrimSpace(address.value())
		origin, err := project.Origin(raw)
		if err != nil {
			return nil, err
		}
		u, _ := url.Parse(raw)
		if (u.EscapedPath() != "" && u.EscapedPath() != "/") || strings.ContainsAny(raw, "?#") {
			return nil, project.Fail("invalid_input", "enter only the scheme, host and optional port")
		}
		if m.credentials.Sanitize(origin) != origin {
			return nil, project.Fail("invalid_input", "the origin contains a protected credential; enter only the scheme, host and optional port")
		}
		env := scope.value()
		lines := []string{origin, "Allows spec imports for this project on this machine."}
		approve := func() error { return project.ApproveOrigin(m.root, env, origin) }
		if env == "" {
			approve = func() error { return project.ApproveSourceOrigin(m.root, origin) }
		} else {
			lines[1] = "Allows interactive requests in " + envs[scope.choice-1].Name + ". Saved in the project."
		}
		m.modal = (&choiceModal{title: "Approve origin?", lines: lines, back: f,
			options: []choiceOption{{label: "Cancel"}, {label: "Approve origin", run: func(m *Model) tea.Cmd {
				m.finishApproval(approve(), "Origin approved")
				return nil
			}}}}).open()
		return nil, nil
	}
	return form
}

func (m *Model) revokeApproval(back modal, target, effect string, revoke func() error) {
	m.modal = (&choiceModal{title: "Revoke approval?", lines: []string{target, effect}, back: back,
		options: []choiceOption{{label: "Keep approval"}, {
			label: "Revoke", destructive: true, danger: true, consequence: "remove this approval",
			run: func(m *Model) tea.Cmd {
				m.finishApproval(revoke(), "Approval revoked")
				return nil
			},
		}}}).open()
}

func (m *Model) finishApproval(err error, message string) {
	if err != nil {
		m.fail(err)
		return
	}
	m.sync()
	m.openAccessManager()
	m.ok(message)
}

func (m *Model) authorize(e project.Resource, back modal) {
	r, err := project.ReviewAccess(m.root, e.ID)
	if err != nil {
		m.fail(err)
		return
	}
	lines := []string{"This grants CLI access on this machine for " + e.Name + ".", "Changing destinations or credentials revokes access."}
	if r.Classification == "production" {
		lines = append(lines, "Production runs still require --confirm.")
	}
	details := []string{bold.Render("Exact origins and base URLs")}
	for _, id := range sortedKeys(r.BaseURLs) {
		details = append(details, m.moduleName(id)+" · "+r.Origins[id], quiet.Render(r.BaseURLs[id]))
	}
	if len(r.Bindings) > 0 {
		details = append(details, bold.Render("Protected credentials"))
		details = append(details, sortedKeys(r.Bindings)...)
	}
	options := []choiceOption{{label: "Cancel"}}
	if len(r.BaseURLs) == 0 {
		lines = append(lines, "Configure a base URL before allowing CLI access.")
	} else {
		options = append(options, choiceOption{label: "Allow CLI access", danger: r.Classification == "production", run: func(m *Model) tea.Cmd {
			err := project.ApproveAccess(m.root, r)
			message := "The CLI can now send requests to " + e.Name
			if back != nil {
				m.finishApproval(err, message)
			} else if err != nil {
				m.fail(err)
			} else {
				m.ok(message)
			}
			return nil
		}})
	}
	m.modal = (&choiceModal{title: "Allow the CLI to use " + e.Name + "?", lines: lines,
		below: details, options: options, back: back}).open()
}
