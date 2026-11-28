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
	"github.com/charmbracelet/x/ansi"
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
				f.previewRefresh(m, p, candidate)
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

func (f *importFlow) previewRefresh(m *Model, p project.RefreshPreview, candidate *project.SourceCandidate) {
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
	lines := []string{quiet.Render(location)}
	var details []string
	hidden := false
	before := make(map[string]project.Endpoint, len(f.source.Endpoints))
	for _, e := range f.source.Endpoints {
		before[e.ID] = e
	}
	// Changed operations line their changes up after the longest path.
	pathWidth := 0
	for _, e := range p.Changed {
		pathWidth = max(pathWidth, ansi.StringWidth(e.Path))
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
		heading := g.style.Bold(true).Render(fmt.Sprintf("%s %d %s", g.mark, len(g.endpoints), g.label))
		lines = append(lines, "", heading)
		details = append(details, heading)
		for i, e := range g.endpoints {
			line := g.style.Render("  " + g.mark + " " + pad(e.Method, 7) + " " + e.Path)
			if g.mark == "~" {
				if changes := refreshOperationChanges(before[e.ID], e); changes != "" {
					line = g.style.Render("  " + g.mark + " " + pad(e.Method, 7) + " " + pad(e.Path, pathWidth) + "  " + changes)
				}
			}
			details = append(details, line)
			if i < 3 {
				lines = append(lines, line)
			}
		}
		if len(g.endpoints) > 3 {
			hidden = true
			lines = append(lines, quiet.Render(fmt.Sprintf("  …and %d more (v details)", len(g.endpoints)-3)))
		}
	}
	lines = append(lines, "", infoStyle.Bold(true).Render("ℹ Saved inputs are kept"), m.keptInputs(f.source))
	removed := map[string]project.Endpoint{}
	for _, e := range p.Removed {
		removed[e.ID] = e
	}
	var missing []project.CaseResource
	for _, c := range p.Cases {
		if _, ok := removed[c.Request.EndpointID]; ok {
			missing = append(missing, c)
			details = append(details, c.Name+" — operation removed; marked missing")
		}
	}
	switch {
	case len(missing) == 1:
		e := removed[missing[0].Request.EndpointID]
		lines = append(lines, "1 saved request uses "+e.Method+" "+e.Path+"; it stays, marked missing, until you delete it.")
	case len(missing) > 1:
		hidden = true
		lines = append(lines, fmt.Sprintf("%d saved requests use removed operations; they stay, marked missing, until you delete them (v details).", len(missing)))
	}
	details = append(details, p.Diagnostics...)
	if len(p.Diagnostics) > len(missing) {
		hidden = true
		lines = append(lines, warnStyle.Render("Some preserved inputs may need corrections (v details)."))
	}

	keep := f.cancelOption()
	c := &choiceModal{title: title, lines: lines, options: []choiceOption{keep}, cancel: keep.run, escLabel: "back", bleed: true}
	if len(p.Conflicts) > 0 {
		hidden = true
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
	// Details open with v only when the screen leaves something out.
	f.details = nil
	if hidden {
		f.details = details
	}
	f.choice = c.open()
}

// keptInputs says how many saved requests and scenarios use the source,
// whose values a refresh keeps.
func (m *Model) keptInputs(source *project.Specification) string {
	ids := map[string]bool{}
	for _, e := range source.Endpoints {
		ids[e.ID] = true
	}
	cases := map[string]bool{}
	for _, c := range m.data.cases {
		if ids[c.Request.EndpointID] {
			cases[c.ID] = true
		}
	}
	scenarios := 0
	for _, s := range m.data.scenarios {
		for _, step := range s.Steps {
			if cases[step.CaseID] {
				scenarios++
				break
			}
		}
	}
	if len(cases) == 0 {
		return "Nothing saved uses this spec yet."
	}
	text := fmt.Sprintf("%d saved request%s", len(cases), plural(len(cases), "", "s"))
	if scenarios > 0 {
		text += fmt.Sprintf(" and %d scenario%s", scenarios, plural(scenarios, "", "s"))
	}
	if len(cases) == 1 && scenarios == 0 {
		return text + " keeps its values."
	}
	return text + " keep their values."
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
			if key == "requestBody" {
				if body := bodyChanges(before.Operation[key], after.Operation[key]); len(body) > 0 {
					changes = append(changes, body...)
					continue
				}
				changes = append(changes, "request body changed")
				continue
			}
			changes = append(changes, key+" changed")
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

// bodyChanges names the top-level JSON body properties a refresh adds or
// drops, and those whose required flag changes: "body adds tag (optional)".
// It returns nothing when the bodies differ in some other way.
func bodyChanges(before, after any) []string {
	props := func(body any) (map[string]any, map[string]bool, bool) {
		b, _ := body.(map[string]any)
		content, _ := b["content"].(map[string]any)
		media, _ := content["application/json"].(map[string]any)
		schema, _ := media["schema"].(map[string]any)
		p, ok := schema["properties"].(map[string]any)
		required := map[string]bool{}
		names, _ := schema["required"].([]any)
		for _, n := range names {
			if s, ok := n.(string); ok {
				required[s] = true
			}
		}
		return p, required, ok
	}
	oldProps, oldRequired, okBefore := props(before)
	newProps, newRequired, okAfter := props(after)
	if !okAfter && !okBefore {
		return nil
	}
	state := func(required bool) string {
		if required {
			return "required"
		}
		return "optional"
	}
	var out []string
	for _, name := range slices.Sorted(maps.Keys(newProps)) {
		if _, ok := oldProps[name]; !ok {
			out = append(out, "body adds "+name+" ("+state(newRequired[name])+")")
		} else if oldRequired[name] != newRequired[name] {
			out = append(out, "body "+name+" is now "+state(newRequired[name]))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(oldProps)) {
		if _, ok := newProps[name]; !ok {
			out = append(out, "body drops "+name)
		}
	}
	return out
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
