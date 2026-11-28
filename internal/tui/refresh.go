package tui

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

func (m *Model) refreshSource() tea.Cmd {
	source := m.selectedSource()
	if source == nil {
		m.say("Import an API first")
		return nil
	}
	f := &importFlow{dir: m.root, location: source.Location, source: source}
	m.importing = f
	return f.reviewRefresh(m, "", nil)
}

func (f *importFlow) reviewRefresh(m *Model, token string, candidate *project.SourceCandidate) tea.Cmd {
	title, location := "Reading the spec", f.location
	if candidate != nil {
		location = candidate.Location
	}
	if token != "" {
		title = "Applying refresh"
	}
	return f.work(m, title, location, token != "", func(opts project.SourceImportOptions) applyMsg {
		var p project.RefreshPreview
		var err error
		if candidate != nil {
			p, err = project.RefreshSourceCandidate(f.dir, f.source.ID, token, token == "", opts, *candidate)
		} else {
			p, err = project.RefreshSpecification(f.dir, f.source.ID, token, token == "", opts)
		}
		cancelled := err != nil && opts.Context.Err() != nil
		return func(m *Model) tea.Cmd {
			var failure *project.Error
			switch {
			case cancelled:
				return f.cancelOption().run(m)
			case token == "" && candidate == nil && errors.As(err, &failure) && failure.ImportIssue == project.ImportDiscovery:
				return f.discover(m, f.location)
			case token == "" && candidate == nil && f.source.DiscoveryURL != "" &&
				errors.As(err, &failure) && failure.Missing != nil && failure.Missing.Kind == "source" &&
				failure.Missing.Name == project.SanitizedDestination(f.location):
				return f.discover(m, f.source.DiscoveryURL)
			case err != nil:
				f.showProblem(err, nil)
			case token == "":
				f.previewRefresh(p, candidate)
			default:
				f.finishRefresh(m, p)
			}
			return nil
		}
	})
}

func (f *importFlow) sourceName() string {
	info, _ := f.source.Base["info"].(map[string]any)
	if title, _ := info["title"].(string); title != "" {
		return title
	}
	return filepath.Base(f.location)
}

func refreshCounts(p project.RefreshPreview) string {
	return fmt.Sprintf("%d added, %d removed, %d changed", len(p.Added), len(p.Removed), len(p.Changed))
}

func (f *importFlow) previewRefresh(p project.RefreshPreview, candidate *project.SourceCandidate) {
	title := "Refresh " + f.sourceName()
	if f.source.Mode == "url" {
		u, _ := url.Parse(f.location)
		title += " from " + u.Host
	}
	info, _ := f.source.Base["info"].(map[string]any)
	version, _ := info["version"].(string)
	location := f.location
	if candidate != nil {
		location = candidate.Location
	}
	if f.source.Mode != "url" {
		location = homePath(location)
	}
	if version != "" && p.IncomingVersion != "" {
		location += " · " + version + " → " + p.IncomingVersion
	}
	lines := []string{quiet.Render(location), ""}
	var details []string
	before := make(map[string]project.Endpoint, len(f.source.Endpoints))
	for _, e := range f.source.Endpoints {
		before[e.ID] = e
	}
	for _, g := range []struct {
		label, mark string
		style       lipglossStyle
		endpoints   []project.Endpoint
	}{
		{"added", "+", okStyle, p.Added},
		{"removed", "−", badStyle, p.Removed},
		{"changed", "~", warnStyle, p.Changed},
	} {
		heading := g.style.Render(fmt.Sprintf("%s %d %s", g.mark, len(g.endpoints), g.label))
		lines = append(lines, heading)
		details = append(details, heading)
		for i, e := range g.endpoints {
			line := "  " + g.style.Render(g.mark) + " " + methodStyle(e.Method).Render(pad(e.Method, 7)) + " " + e.Path
			if g.mark == "~" {
				if changes := refreshOperationChanges(before[e.ID], e); changes != "" {
					line += quiet.Render("  " + changes)
				}
			}
			details = append(details, line)
			if i < 3 {
				lines = append(lines, line)
			}
		}
		if len(g.endpoints) > 3 {
			lines = append(lines, quiet.Render(fmt.Sprintf("  …and %d more (v details)", len(g.endpoints)-3)))
		}
	}
	lines = append(lines, "", bold.Render("ℹ Saved inputs are kept"),
		"Saved requests and scenarios keep their values.")
	removed := map[string]bool{}
	for _, e := range p.Removed {
		removed[e.ID] = true
	}
	missing := 0
	for _, c := range p.Cases {
		if removed[c.Request.EndpointID] {
			missing++
			details = append(details, c.Name+" — operation removed; marked missing")
		}
	}
	if missing > 0 {
		lines = append(lines, warnStyle.Render(fmt.Sprintf("%d saved request%s will be marked missing.", missing, plural(missing, "", "s"))))
	}
	details = append(details, p.Diagnostics...)
	if len(p.Diagnostics) > missing {
		lines = append(lines, warnStyle.Render("Some preserved inputs may need corrections (v details)."))
	}

	keep := f.cancelOption()
	c := &choiceModal{title: title, lines: lines, options: []choiceOption{keep}, cancel: keep.run, escLabel: "back"}
	if len(p.Conflicts) > 0 {
		c.title = "This refresh has conflicts"
		c.lines = append(c.lines, warnStyle.Render("Resolve conflicting local contract edits before refreshing (v details)."))
		details = append(details, p.Conflicts...)
	} else {
		apply := choiceOption{label: "Apply refresh", run: func(m *Model) tea.Cmd { return f.reviewRefresh(m, p.Token, candidate) }}
		if n := len(p.Removed); n > 0 {
			apply.destructive = true
			apply.consequence = fmt.Sprintf("removes %d operation%s", n, plural(n, "", "s"))
		}
		c.options = append(c.options, apply)
	}
	f.details = details
	f.choice = c.open()
}

func refreshOperationChanges(before, after project.Endpoint) string {
	oldParams := map[[2]string]bool{}
	for _, p := range endpointParams(before) {
		oldParams[[2]string{p.in, p.name}] = p.required
	}
	var changes []string
	for _, p := range endpointParams(after) {
		if required, exists := oldParams[[2]string{p.in, p.name}]; exists && required != p.required {
			state := "optional"
			if p.required {
				state = "required"
			}
			changes = append(changes, p.name+" is now "+state)
		}
	}
	sections := make(map[string]any, len(before.Operation)+len(after.Operation))
	maps.Copy(sections, before.Operation)
	maps.Copy(sections, after.Operation)
	for _, key := range slices.Sorted(maps.Keys(sections)) {
		if key == "parameters" && len(changes) > 0 {
			continue
		}
		if !reflect.DeepEqual(before.Operation[key], after.Operation[key]) {
			label := key
			if key == "requestBody" {
				label = "request body"
			}
			changes = append(changes, label+" changed")
		}
	}
	if !reflect.DeepEqual(before.PathInputs, after.PathInputs) && len(changes) == 0 {
		changes = append(changes, "path-level inputs changed")
	}
	if !reflect.DeepEqual(before.Context, after.Context) {
		changes = append(changes, "inherited contract changed")
	}
	return strings.Join(changes, "; ")
}

func (f *importFlow) finishRefresh(m *Model, p project.RefreshPreview) {
	approvalErr := project.ApproveSourceOrigins(f.dir, slices.Sorted(maps.Keys(f.approved)))
	m.importing = nil
	m.sync()
	m.goToPlace(endpointsPlace)
	if m.schemas {
		m.leaveSchemas()
	}
	message := "Refreshed " + f.sourceName() + ": " + refreshCounts(p)
	if approvalErr != nil {
		m.warn(message + "; could not save origin approvals")
	} else {
		m.ok(message)
	}
}
