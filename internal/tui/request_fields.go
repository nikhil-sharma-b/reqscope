package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/google/uuid"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

// fieldLabel is the FieldRow label column. Names longer than it are cut so
// values line up down the pane.
const fieldLabel = 16

// optionalSection holds contract inputs that are not part of the request
// until the person adds them.
const optionalSection = "Optional, not sent"

var secretRef = regexp.MustCompile(`\{\{\s*secret:[^{}]*\}\}`)

// rows lays the request out as the sections a person fills in: what the
// request sends, then the contract's optional inputs it does not.
func (m *Model) rows(d *draft) []formRow {
	r := d.request
	var rows []formRow
	adding := func(prefix string) bool { return d.editing != nil && d.editKey == "add:"+prefix }
	if r.EndpointID == "" {
		rows = append(rows, formRow{key: "url", kind: rowURL, label: "URL", value: r.URL})
		if len(m.moduleChoices()) > 0 {
			name := "none, use a full URL"
			if r.Module != "" {
				name = m.moduleName(r.Module)
			}
			rows = append(rows, formRow{key: "module", kind: rowModule, label: "API", value: name})
		}
	}
	_, route := m.caseRoute(r)
	for _, name := range pathParams(route) {
		row := formRow{key: "path:" + name, section: "Path", label: name, value: r.Path[name], kind: rowValue, required: true}
		if g, ok := d.suggestion("path", name); ok {
			row.guide = &g
		}
		rows = append(rows, row)
	}
	pairs := func(section, in, prefix string, fields []project.RequestField, first []formRow) {
		present := map[string]bool{}
		for _, f := range fields {
			present[strings.ToLower(f.Name)] = true
		}
		var defaults, missing []formRow
		for _, g := range d.guidedFor(in) {
			if present[strings.ToLower(g.Name)] {
				continue
			}
			switch {
			case g.Required:
				missing = append(missing, formRow{key: "g" + prefix + ":" + g.Name, section: section, label: g.Name, kind: rowGhost, required: true, guide: &g})
			case g.Schema["default"] != nil:
				defaults = append(defaults, formRow{key: "d" + prefix + ":" + g.Name, section: section, label: g.Name, value: exampleText(g.Schema["default"]), kind: rowDefault, guide: &g})
			}
		}
		rows = append(rows, first...)
		rows = append(rows, defaults...)
		for i, f := range fields {
			rows = append(rows, formRow{key: prefix + ":" + strconv.Itoa(i), section: section, label: f.Name, value: f.Value, kind: rowValue})
		}
		rows = append(rows, missing...)
		if adding(prefix) {
			rows = append(rows, formRow{key: "add:" + prefix, section: section, kind: rowAdd})
		}
	}
	pairs("Query", "query", "query", r.Query, nil)
	var contentType []formRow
	if m.hasBody(d) && r.BodyType != "form" && r.BodyType != "multipart" && r.ContentType != "" {
		kind := rowValue
		if r.ContentType == d.contractType {
			kind = rowDefault
		}
		contentType = append(contentType, formRow{key: "ctype", section: "Headers", label: "Content-Type", value: r.ContentType, kind: kind})
	}
	pairs("Headers", "header", "header", r.Headers, contentType)
	if m.hasBody(d) {
		rows = append(rows, m.bodyRows(d)...)
	}
	for _, name := range sortedKeys(r.Variables) {
		rows = append(rows, formRow{key: "var:" + name, section: "Variables", label: name, value: r.Variables[name], kind: rowValue})
	}
	if adding("var") {
		rows = append(rows, formRow{key: "add:var", section: "Variables", kind: rowAdd})
	}
	return append(rows, d.optionalRows()...)
}

func (m *Model) bodyRows(d *draft) []formRow {
	r := d.request
	var rows []formRow
	switch r.BodyType {
	case "form", "multipart":
		rows = append(rows, formRow{key: "body", section: "Body", label: "body", value: bodyLabel(r.BodyType), kind: rowBody})
		present := map[string]bool{}
		for i, f := range r.Form {
			present[f.Name] = true
			value := f.Value
			if f.File != "" {
				value = "@" + m.displayPath(f.File)
			}
			rows = append(rows, formRow{key: "form:" + strconv.Itoa(i), section: "Body", label: f.Name, value: value, kind: rowValue})
		}
		for _, g := range d.guided {
			if (g.In == "form" || g.In == "file") && !present[g.Name] {
				ghost := ghostText(g)
				if g.In == "file" {
					ghost = "a file — press " + m.keyName(actAttach) + " to attach"
				}
				rows = append(rows, formRow{key: "g" + g.In + ":" + g.Name, section: "Body", label: g.Name, ghost: ghost, kind: rowGhost, required: g.Required, guide: &g})
			}
		}
		if d.editing != nil && d.editKey == "add:form" {
			rows = append(rows, formRow{key: "add:form", section: "Body", kind: rowAdd})
		}
	default:
		value := ""
		switch {
		case r.BodyFile != "":
			value = "@" + m.displayPath(r.BodyFile)
		case r.Body != "":
			n := strings.Count(strings.TrimRight(r.Body, "\n"), "\n") + 1
			value = fmt.Sprintf("%d line%s", n, plural(n, "", "s"))
		}
		row := formRow{key: "body", section: "Body", label: "body", value: value, kind: rowBody}
		if g, ok := d.suggestion("body", "body"); ok {
			row.required, row.guide = g.Required, &g
			if g.Suggestion != nil {
				row.ghost = m.keyName(actEdit) + " starts from the contract example"
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// hasBody is whether the request has a body section: it has a body, the
// contract describes one, or it is not tied to a contract at all.
func (m *Model) hasBody(d *draft) bool {
	r := d.request
	if r.EndpointID == "" || r.Body != "" || r.BodyFile != "" || r.BodyType == "form" || r.BodyType == "multipart" {
		return true
	}
	_, ok := d.suggestion("body", "body")
	return ok
}

// optionalRows are the contract's optional query and header inputs the
// request does not send yet. Inputs with a default are listed in their
// section instead, since leaving them out means the server's default.
func (d *draft) optionalRows() []formRow {
	var rows []formRow
	for _, place := range []struct{ in, prefix string }{{"query", "query"}, {"header", "header"}} {
		present := map[string]bool{}
		fields := d.request.Query
		if place.in == "header" {
			fields = d.request.Headers
		}
		for _, f := range fields {
			present[strings.ToLower(f.Name)] = true
		}
		for _, g := range d.guidedFor(place.in) {
			if g.Required || g.Schema["default"] != nil || present[strings.ToLower(g.Name)] {
				continue
			}
			value, note := optionalHint(g)
			rows = append(rows, formRow{key: "o" + place.prefix + ":" + g.Name, section: optionalSection, label: g.Name, value: value, note: note, kind: rowOptional, guide: &g})
		}
	}
	return rows
}

// hasOptional is whether the contract has optional inputs at all, so an
// empty optional section can say none are left.
func (d *draft) hasOptional() bool {
	for _, g := range d.guided {
		if (g.In == "query" || g.In == "header") && !g.Required && g.Schema["default"] == nil {
			return true
		}
	}
	return false
}

// optionalHint is what an optional input would start as, and where that
// value comes from.
func optionalHint(g project.GuidedField) (string, string) {
	if g.Suggestion != nil {
		return exampleText(g.Suggestion), "(example)"
	}
	if enum, ok := g.Schema["enum"].([]any); ok && len(enum) > 0 {
		return exampleText(enum[0]), "(allowed)"
	}
	if format, ok := g.Schema["format"].(string); ok && format != "" {
		return format, "(format)"
	}
	if kind, ok := g.Schema["type"].(string); ok && kind != "" {
		return "", "(" + kind + ")"
	}
	return "", ""
}

// optionalValue is the value an optional input is added with, or "" when
// the person has to type one.
func (m *Model) optionalValue(g project.GuidedField) string {
	if g.Suggestion != nil {
		return exampleText(g.Suggestion)
	}
	if enum, ok := g.Schema["enum"].([]any); ok && len(enum) > 0 {
		return exampleText(enum[0])
	}
	switch g.Schema["format"] {
	case "uuid":
		return uuid.NewString()
	case "date-time":
		return m.clock().UTC().Format(time.RFC3339)
	case "date":
		return m.clock().UTC().Format(time.DateOnly)
	}
	return ""
}

// addOptional moves an optional input into the request, with its value
// when one can be suggested and an open field when not.
func (m *Model) addOptional(d *draft, row formRow) {
	prefix := strings.TrimPrefix(strings.SplitN(row.key, ":", 2)[0], "o")
	value := ""
	if row.guide != nil {
		value = m.optionalValue(*row.guide)
	}
	if value == "" {
		d.editing, d.editKey = newInput("", "value"), row.key
		return
	}
	m.commitEdit(d, row.key, value)
	m.selectRow(d, prefix+":"+strconv.Itoa(m.lastIndex(d, prefix)))
}

func (m *Model) lastIndex(d *draft, prefix string) int {
	if prefix == "header" {
		return len(d.request.Headers) - 1
	}
	return len(d.request.Query) - 1
}

func (m *Model) selectRow(d *draft, key string) {
	for i, r := range m.rows(d) {
		if r.key == key {
			d.cursor = i
			return
		}
	}
}

// schemaType names an input's type for the field row.
func schemaType(g *project.GuidedField) string {
	if g == nil {
		return ""
	}
	if ref, ok := g.Schema["$ref"].(string); ok {
		return ref[strings.LastIndex(ref, "/")+1:]
	}
	kind, _ := g.Schema["type"].(string)
	return kind
}

// schemaHelp describes what an input accepts, for the line under the form
// while it is edited: "Integer, min 1."
func schemaHelp(g *project.GuidedField) string {
	if g == nil {
		return ""
	}
	s := g.Schema
	var parts []string
	if kind, _ := s["type"].(string); kind != "" {
		parts = append(parts, sentence(kind))
	}
	if format, _ := s["format"].(string); format != "" {
		parts = append(parts, "format "+format)
	}
	for _, limit := range []struct{ key, word string }{{"minimum", "min"}, {"maximum", "max"}, {"minLength", "at least"}, {"maxLength", "at most"}} {
		if v, ok := s[limit.key]; ok && v != nil {
			text := limit.word + " " + exampleText(v)
			if strings.HasSuffix(limit.key, "Length") {
				text += " characters"
			}
			parts = append(parts, text)
		}
	}
	if enum, ok := s["enum"].([]any); ok && len(enum) > 0 {
		var names []string
		for _, v := range enum {
			names = append(names, exampleText(v))
		}
		parts = append(parts, "one of "+strings.Join(names, ", "))
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, ", ") + "."
}

// requiredMissing names the required inputs that are still empty.
func (m *Model) requiredMissing(d *draft) []string {
	var names []string
	for _, r := range m.rows(d) {
		if r.required && r.value == "" && r.kind != rowBody {
			names = append(names, r.label)
		}
		if r.kind == rowBody && r.required && r.value == "" {
			names = append(names, "the body")
		}
	}
	return names
}

// listNames joins names as a sentence does: "a", "a and b", "a, b and c".
func listNames(names []string) string {
	if len(names) <= 1 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// draftVars are the variables a request is expanded with: the project's,
// then the active environment's, then its own.
func (m *Model) draftVars(d *draft) map[string]string {
	vars := map[string]string{}
	for k, v := range m.data.snapshot.Manifest.Variables {
		vars[k] = v
	}
	if e, ok := m.envByID(m.data.activeEnv); ok {
		for k, v := range e.Variables {
			vars[k] = v
		}
	}
	for k, v := range d.request.Variables {
		vars[k] = v
	}
	return vars
}

// expandDraftVars fills {{variables}}, leaving secrets and unknown names.
func (m *Model) expandDraftVars(d *draft, s string) string {
	vars := m.draftVars(d)
	return templateParam.ReplaceAllStringFunc(s, func(t string) string {
		if !strings.HasPrefix(t, "{{") {
			return t
		}
		name := strings.TrimSpace(t[2 : len(t)-2])
		if v, ok := vars[name]; ok && !strings.HasPrefix(name, "secret:") {
			return v
		}
		return t
	})
}

// unsetVariables lists the {{variables}} in s that nothing defines.
func (m *Model) unsetVariables(d *draft, s string) []string {
	vars := m.draftVars(d)
	var out []string
	for _, t := range templateParam.FindAllString(s, -1) {
		if !strings.HasPrefix(t, "{{") {
			continue
		}
		name := strings.TrimSpace(t[2 : len(t)-2])
		if _, ok := vars[name]; !ok && !strings.HasPrefix(name, "secret:") && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

// valueSpans draws a field value: stored credentials masked, with their
// reference beside them.
func (m *Model) valueSpans(d *draft, v string) []span {
	spans := []span{plain(secretRef.ReplaceAllString(v, "••••••••"))}
	if refs := secretRef.FindAllString(v, -1); len(refs) > 0 {
		spans = append(spans, sp("  "+strings.Join(refs, " "), faint))
	}
	return spans
}

// unsetNote warns, under a field, about the variables in it nothing sets
// and where they were looked for.
func (m *Model) unsetNote(d *draft, v string, width int) []string {
	unset := m.unsetVariables(d, v)
	if len(unset) == 0 {
		return nil
	}
	verb := " is not set"
	if len(unset) > 1 {
		verb = " are not set"
	}
	where := "; choose an environment"
	if e, ok := m.envByID(m.data.activeEnv); ok {
		where = " in " + e.Name
	}
	indent := strings.Repeat(" ", fieldLabel+2)
	var out []string
	for _, line := range wrap("▲ "+listNames(unset)+verb+where, width-fieldLabel-2) {
		out = append(out, indent+warnStyle.Render(line))
	}
	return out
}

// destination is the one URL the request will go to, worked out from loaded
// data alone: base URL, filled path and query. Unfilled path inputs stay as
// {name}; secrets stay as their reference. The URL is never cut short.
func (m *Model) destination(d *draft) (string, bool) {
	r := d.request
	if r.Disconnected {
		return "This endpoint was removed from the contract. Press " + m.keyName(actEditRaw) + " to relink or detach it.", false
	}
	e, ok := m.envByID(m.data.activeEnv)
	if !ok {
		return "Choose an environment to see where this goes (" + m.keyName(actEnvironment) + ")", false
	}
	_, route := m.caseRoute(r)
	module := r.Module
	if ep, ok := m.data.endpoints[r.EndpointID]; ok && module == "" {
		module = ep.ModuleID
	}
	expand := func(s string) string {
		s = templateParam.ReplaceAllStringFunc(s, func(t string) string {
			if !strings.HasPrefix(t, "{{") {
				if v := r.Path[t[1:len(t)-1]]; v != "" {
					return url.PathEscape(v)
				}
			}
			return t
		})
		return m.expandDraftVars(d, s)
	}
	target := expand(route)
	if !isURL(target) {
		base := ""
		if m.data.reviewEnv == e.ID {
			base = m.data.review.BaseURLs[module]
		}
		if base == "" {
			base = e.BaseURLs[module]
		}
		if base == "" {
			if module == "" {
				return "Choose an API below, or type a full URL", false
			}
			return "No base URL for " + m.moduleName(module) + " in " + e.Name + ". Add one in Environments (" + m.keyName(actTab5) + ").", false
		}
		target = strings.TrimRight(expand(base), "/") + "/" + strings.TrimLeft(target, "/")
	}
	// Credentials in the address and fragments are never shown; the query
	// is cut by hand rather than re-encoded so unfilled {params} read as
	// they were written.
	if u, err := url.Parse(target); err == nil && u.User != nil {
		target = strings.Replace(target, u.User.String()+"@", "", 1)
	}
	if i := strings.Index(target, "#"); i >= 0 {
		target = target[:i]
	}
	if len(r.Query) > 0 {
		// Sorted by name as the sender encodes them, so the line matches
		// what goes out.
		query := append([]project.RequestField(nil), r.Query...)
		sort.SliceStable(query, func(i, j int) bool { return query[i].Name < query[j].Name })
		var parts []string
		for _, f := range query {
			parts = append(parts, queryText(f.Name)+"="+queryText(m.expandDraftVars(d, f.Value)))
		}
		sep := "?"
		if strings.Contains(target, "?") {
			sep = "&"
		}
		target += sep + strings.Join(parts, "&")
	}
	return target, true
}

// queryText escapes a query name or value, keeping {{references}} legible.
func queryText(s string) string {
	return strings.NewReplacer("%7B", "{", "%7D", "}", "%3A", ":").Replace(url.QueryEscape(s))
}

// draftSource is the request line's second row: where the draft came from.
func (m *Model) draftSource(d *draft) string {
	r := d.request
	ep, linked := m.data.endpoints[r.EndpointID]
	switch {
	case d.caseRes != nil && linked:
		return "saved under " + ep.Method + " " + ep.Path
	case d.caseRes != nil:
		return "saved request"
	case linked:
		return "from the contract for " + ep.Method + " " + ep.Path
	}
	return "a new request"
}

// state is the request line's right end: whether the draft is saved.
func (d *draft) state() string {
	if d.caseRes == nil {
		return quiet.Render("unsaved")
	}
	name := d.caseRes.Name
	switch {
	case d.deleted:
		return warnStyle.Render("deleted on disk · " + name)
	case d.conflict != nil:
		return warnStyle.Render("changed on disk · " + name)
	case d.dirty():
		return warnStyle.Render("edited · " + name)
	}
	return quiet.Render("saved · " + name)
}

// requestLine is the method, the one resolved URL and the draft state, with
// the source on the second row. A URL too long for the row wraps; it is
// never cut.
func (m *Model) requestLine(d *draft, width int) []string {
	method, _ := m.caseRoute(d.request)
	dest, ok := m.destination(d)
	state := d.state()
	indent := strings.Repeat(" ", 9)
	room := max(10, width-10)
	var chunks []string
	if ok {
		chunks = strings.Split(ansi.Hardwrap(dest, room, false), "\n")
	} else {
		chunks = wrap(dest, room)
	}
	style := func(s string) string {
		if ok {
			return styledPath(s, lipglossPlain)
		}
		return warnStyle.Render(s)
	}
	right := func(left, right string) string {
		gap := width - 1 - ansi.StringWidth(left) - ansi.StringWidth(right)
		if right == "" || gap < 2 {
			return left
		}
		return left + strings.Repeat(" ", gap) + right
	}
	lines := []string{}
	for i, c := range chunks {
		lead := indent
		if i == 0 {
			lead = " " + methodStyle(method).Render(pad(method, 8))
		}
		lines = append(lines, lead+style(c))
	}
	source := indent + quiet.Render(m.draftSource(d))
	if last := lines[len(lines)-1]; ansi.StringWidth(last)+ansi.StringWidth(state)+3 <= width {
		lines[len(lines)-1] = right(last, state)
		return append(lines, source)
	}
	return append(lines, right(source, state))
}

// schemaName is the named schema an input's schema is a copy of, or its
// type when it is not a plain object.
func (m *Model) schemaName(d *draft, s map[string]any) string {
	if ep, ok := m.data.endpoints[d.request.EndpointID]; ok {
		if spec := m.specByID(ep.SourceID); spec != nil {
			if name := m.schemaIndex(spec).name(s); name != "" {
				return name
			}
		}
	}
	if kind, _ := s["type"].(string); kind != "object" {
		return kind
	}
	return ""
}

// sectionTitle opens a section: its name, with what its rows mean where
// that is not obvious — the syntax of query and header rows, the body's
// media type and schema.
func (m *Model) sectionTitle(d *draft, section string, rows []formRow) string {
	note := ""
	switch section {
	case "Query", "Headers":
		for _, r := range rows {
			if r.section == section && (r.kind == rowAdd || r.kind == rowValue && r.key != "ctype") {
				note = map[string]string{"Query": "?name=value in the URL", "Headers": "Name: value"}[section]
			}
		}
	case "Body":
		r := d.request
		note = bodyLabel(r.BodyType)
		if r.ContentType != "" && r.BodyType != "form" && r.BodyType != "multipart" {
			note = r.ContentType
		}
		if g, ok := d.suggestion("body", "body"); ok {
			if name := m.schemaName(d, g.Schema); name != "" {
				note += " · " + name
			}
		}
	}
	title := bold.Render(section)
	if note != "" {
		title += "  " + quiet.Render(note)
	}
	return " " + title
}

// formNote is the line under the form: what the selected field takes while
// it is edited, otherwise what enter does on the rows in view.
func (m *Model) formNote(d *draft, rows []formRow) string {
	var current formRow
	if d.cursor < len(rows) {
		current = rows[d.cursor]
	}
	if d.editing != nil {
		help := schemaHelp(current.guide)
		if current.kind == rowBody || current.key == "url" {
			help = ""
		}
		if help != "" {
			help += " "
		}
		return help + m.keyName(actEdit) + " keeps it, esc discards it."
	}
	if current.kind == rowBody && d.bodyDiff != nil {
		return sentence(m.keyName(actEdit)) + " opens the editor again."
	}
	for _, r := range rows {
		if r.kind == rowOptional {
			return sentence(m.keyName(actEdit)) + " on an optional row adds it."
		}
	}
	return ""
}

func (m *Model) formLines(d *draft, width, height int, focused bool) []string {
	rows := m.rows(d)
	d.cursor = max(0, min(d.cursor, len(rows)-1))
	lines := []string{""}
	if len(rows) == 0 {
		return append(lines, " "+quiet.Render("Nothing to fill in. Press "+m.keyName(actSend)+" to send."))
	}
	cursorLine := 0
	section := ""
	optional := false
	for i, r := range rows {
		if r.section != section {
			section = r.section
			if len(lines) > 1 {
				lines = append(lines, "")
			}
			lines = append(lines, m.sectionTitle(d, section, rows))
		}
		optional = optional || r.kind == rowOptional
		if i == d.cursor {
			cursorLine = len(lines)
		}
		lines = append(lines, m.formRowLine(d, r, i == d.cursor, focused && i == d.cursor, width))
		if r.kind == rowValue && !(i == d.cursor && d.editing != nil) {
			lines = append(lines, m.unsetNote(d, r.value, width)...)
		}
		if r.kind == rowBody && r.value != "" && d.request.BodyType != "form" && d.request.BodyType != "multipart" {
			lines = append(lines, m.bodyExtra(d, width, height)...)
		}
	}
	if !optional && d.hasOptional() {
		lines = append(lines, "", m.sectionTitle(d, optionalSection, nil), " "+quiet.Render("none left"))
	}
	if note := m.formNote(d, rows); note != "" {
		lines = append(lines, "")
		for _, line := range wrap(note, width-1) {
			lines = append(lines, " "+quiet.Render(line))
		}
	}
	margin := 2
	if cursorLine < d.offset+margin {
		d.offset = cursorLine - margin
	}
	if cursorLine >= d.offset+height-margin {
		d.offset = cursorLine - height + margin + 1
	}
	d.offset = max(0, min(d.offset, len(lines)-height))
	if d.offset > 0 {
		lines = lines[d.offset:]
	}
	return lines
}

// bodyExtra shows the body under its row: the last edit as a diff, or the
// start of the body.
func (m *Model) bodyExtra(d *draft, width, height int) []string {
	limit := max(3, height/3)
	var out []string
	if d.bodyDiff != nil {
		near := func(i int) bool {
			for j := max(0, i-1); j <= min(len(d.bodyDiff)-1, i+1); j++ {
				if d.bodyDiff[j].op != ' ' {
					return true
				}
			}
			return false
		}
		gap := false
		for i, l := range d.bodyDiff {
			if len(d.bodyDiff) > limit && !near(i) {
				if !gap {
					out = append(out, "   "+quiet.Render("…"))
				}
				gap = true
				continue
			}
			gap = false
			switch l.op {
			case '-':
				out = append(out, "   "+badStyle.Render(clip("- "+l.text, width-3)))
			case '+':
				out = append(out, "   "+okStyle.Render(clip("+ "+l.text, width-3)))
			default:
				out = append(out, "   "+quiet.Render(clip("  "+l.text, width-3)))
			}
		}
		return out
	}
	preview := bodyPreview(d.request, width-4)
	for j, line := range preview {
		if j >= limit {
			return append(out, "    "+quiet.Render(fmt.Sprintf("… %d more lines", len(preview)-limit)))
		}
		out = append(out, "    "+line)
	}
	return out
}

func (m *Model) formRowLine(d *draft, r formRow, current, selected bool, width int) string {
	gutter := " "
	if selected {
		gutter = accent.Render("▌")
	}
	editing := current && d.editing != nil
	label := r.label
	if r.kind == rowAdd {
		label = "+ add"
	}
	labelStyle := lipglossPlain
	if r.kind == rowOptional || r.kind == rowAdd {
		labelStyle = quiet
	}
	spans := []span{sp(pad(label, fieldLabel)+" ", labelStyle)}
	if editing {
		return gutter + row(spans, fieldLabel+1, selected) + d.editing.view(width-fieldLabel-2, true)
	}
	switch {
	case r.kind == rowBody:
		spans = append(spans, m.bodySpans(d, r)...)
	case r.kind == rowOptional:
		if r.value != "" {
			spans = append(spans, sp(r.value, quiet), plain("  "))
		}
		spans = append(spans, sp(r.note, faint))
	case r.kind == rowDefault:
		spans = append(spans, sp(r.value+" (default)", faint))
	case r.kind == rowURL && r.value == "":
		spans = append(spans, sp("enter a path or full URL", quiet))
	case r.kind == rowURL:
		spans = append(spans, pathSpans(r.value)...)
	case r.kind == rowModule:
		spans = append(spans, plain(r.value))
	case r.value == "" && r.required:
		spans = append(spans, sp("required", warnStyle))
		if t := schemaType(r.guide); t != "" {
			spans = append(spans, sp(" · "+t, quiet))
		}
	case r.value == "":
		spans = append(spans, sp(r.ghost, quiet))
	default:
		spans = append(spans, m.valueSpans(d, r.value)...)
	}
	return gutter + row(spans, width-1, selected)
}

func (m *Model) bodySpans(d *draft, r formRow) []span {
	var spans []span
	switch {
	case d.request.BodyType == "form" || d.request.BodyType == "multipart":
		return []span{sp(r.value, quiet)}
	case r.value != "":
		spans = append(spans, plain(r.value))
	case r.required:
		spans = append(spans, sp("required", warnStyle))
	default:
		spans = append(spans, sp("empty", quiet))
	}
	if w := m.editorWait; w != nil && w.key == d.key {
		return append(spans, plain("  "), sp("open in "+w.command, accent))
	}
	if r.value != "" && d.bodyDiff != nil {
		spans = append(spans, plain("  "), sp("changed", warnStyle))
	}
	if r.value == "" && r.ghost != "" {
		spans = append(spans, plain("  "), sp(r.ghost, faint))
	}
	return spans
}

func (m *Model) requestView(width, height int) []string {
	d := m.req
	lines := append(m.requestLine(d, width), "")
	height -= len(lines)
	form := func(w int, focused bool) []string {
		return drawPane(pane{title: "Request", other: m.otherPane("Response"), lines: m.formLines(d, w-4, height-2, focused), focused: focused}, w, height)
	}
	response := func(w int, focused bool) []string {
		body, scroll := m.responseLines(d, w-4, height-2)
		return drawPane(pane{title: "Response" + m.responseState(d), other: m.otherPane("Request"), lines: body, scroll: scroll, focused: focused}, w, height)
	}
	if width >= splitWidth {
		left := width * 52 / 100
		return append(lines, join(height, form(left, !m.respFocus), response(width-left, m.respFocus))...)
	}
	if m.respFocus {
		return append(lines, response(width, true)...)
	}
	return append(lines, form(width, true)...)
}

// responseState follows the response pane's title.
func (m *Model) responseState(d *draft) string {
	switch {
	case d.sending:
		return " · sending"
	case d.cancelled > 0:
		return " · cancelled"
	case d.exchange != nil && d.headers:
		return " · headers"
	}
	return ""
}

// filledPath is the request's path with the path inputs typed so far.
func (m *Model) filledPath(d *draft) string {
	_, route := m.caseRoute(d.request)
	return templateParam.ReplaceAllStringFunc(route, func(t string) string {
		if !strings.HasPrefix(t, "{{") {
			if v := d.request.Path[t[1:len(t)-1]]; v != "" {
				return v
			}
		}
		return t
	})
}

// responseLines is the response pane as it fits, and the scroll position of
// its body for the frame.
func (m *Model) responseLines(d *draft, width, height int) ([]string, scrollInfo) {
	lines := []string{""}
	envName := ""
	if e, ok := m.envByID(m.data.activeEnv); ok {
		envName = e.Name
	}
	switch {
	case m.editorWait != nil && m.editorWait.key == d.key:
		return append(lines, "Waiting for your editor.", quiet.Render("Save and close the file to come back."), "", quiet.Render("Esc stops waiting and keeps the old body.")), scrollInfo{}
	case d.sending:
		method, _ := m.caseRoute(d.request)
		return append(lines, clip("Sending "+method+" "+m.filledPath(d)+" to "+envName+"…", width), "", quiet.Render("Esc cancels. Nothing is retried.")), scrollInfo{}
	case d.cancelled > 0:
		return append(lines, fmt.Sprintf("Cancelled after %.1f s. No response was received.", d.cancelled.Seconds()), "",
			quiet.Render("The server may still have handled it."), "Press "+m.keyName(actSend)+" to send again."), scrollInfo{}
	case d.exchange == nil && m.busy != nil:
		return append(lines, quiet.Render("Preparing the request…")), scrollInfo{}
	case d.exchange == nil:
		if missing := m.requiredMissing(d); len(missing) > 0 {
			return append(lines, warnStyle.Render(clip("Fill "+listNames(missing)+" to send.", width))), scrollInfo{}
		}
		if envName == "" {
			return append(lines, "Press "+m.keyName(actSend)+" to choose where to send it."), scrollInfo{}
		}
		return append(lines, "Press "+m.keyName(actSend)+" to send to "+envName+"."), scrollInfo{}
	}
	ex := d.exchange
	head := lines
	if ex.Status != 0 {
		meta := fmt.Sprintf("%d ms · ", ex.DurationMS)
		if ex.Body == "" && !ex.Binary && !ex.BodyWithheld {
			meta += "empty body"
		} else {
			meta += humanBytes(ex.RetainedBytes)
			if ct := headerValue(ex.Headers, "Content-Type"); ct != "" {
				meta += " · " + strings.TrimSpace(strings.SplitN(ct, ";", 2)[0])
			}
		}
		head = append(head, statusBadge(ex.Status, statusText(ex.Status))+"   "+quiet.Render(clip(meta, max(0, width-20))))
	} else {
		head = append(head, badBadge.Render("no response"))
	}
	if d.find != nil {
		q := d.find.String()
		head = append(head, accent.Render("/ ")+d.find.view(width-20, d.finding)+"  "+quiet.Render(fmt.Sprintf("%d line%s", d.findHits(q), plural(d.findHits(q), "", "s"))))
	}
	if ex.CaseID != "" && !ex.Draft {
		head = append(head, quiet.Render("Sent as saved"))
	} else if ex.CaseID != "" {
		head = append(head, warnStyle.Render("Sent with unsaved edits"))
	}
	for _, c := range ex.Checks {
		mark, style := "✓", okStyle
		switch c.Outcome {
		case "failed":
			mark, style = "✕", badStyle
		case "passed":
		default:
			mark, style = "•", quiet
		}
		text := c.Kind + " " + c.Outcome
		if c.Message != "" {
			text += "  " + c.Message
		}
		head = append(head, style.Render(mark+" ")+clip(text, width-2))
	}
	head = append(head, "")
	var body []string
	switch {
	case d.headers:
		for _, name := range sortedKeys(ex.Headers) {
			for _, v := range ex.Headers[name] {
				body = append(body, clip(pad(strings.ToLower(name), fieldLabel)+" "+v, width))
			}
		}
		body = append(body, "", quiet.Render(sentence(m.keyName(actHeaders))+" shows the body again."))
	case ex.BodyWithheld:
		head = append(head, warnStyle.Render("Body withheld: it held authentication data that could not be safely redacted."))
	case ex.Binary:
		head = append(head, quiet.Render("Binary body; nothing to show or copy."))
	case len(d.body) == 0:
		head = append(head, quiet.Render("Empty body"))
	default:
		body = d.body
		if d.find != nil {
			q := strings.ToLower(d.find.String())
			var hits []string
			for _, line := range body {
				if q == "" || strings.Contains(strings.ToLower(line), q) {
					hits = append(hits, line)
				}
			}
			body = hits
		}
		if ex.Truncated {
			body = append(append([]string(nil), body...), "", warnStyle.Render("Truncated: the rest of the body was not kept, so checks on it are incomplete."))
		}
	}
	room := max(1, height-len(head))
	d.scroll = max(0, min(d.scroll, len(body)-room))
	out := head
	for i := d.scroll; i < len(body) && len(out) < height; i++ {
		out = append(out, clip(jsonLine(body[i]), width))
	}
	return out, scrollInfo{d.scroll, room, len(body)}
}

func (d *draft) findHits(q string) int {
	q = strings.ToLower(q)
	n := 0
	for _, line := range d.body {
		if q == "" || strings.Contains(strings.ToLower(line), q) {
			n++
		}
	}
	return n
}

func headerValue(h map[string][]string, name string) string {
	for k, v := range h {
		if strings.EqualFold(k, name) && len(v) > 0 {
			return v[0]
		}
	}
	return ""
}

// requestHints are the hint bar on the request screen, by what is going on.
func (m *Model) requestHints() []string {
	d := m.req
	send := hintPrimary
	if e, ok := m.envByID(m.data.activeEnv); ok && e.Classification == "production" {
		send = hintDanger
	}
	h := func(key, label string, tone hintTone) string { return m.hint(key, label, tone) }
	focus, back := m.keyName(actFocus), "esc"
	switch {
	case m.editorWait != nil:
		return []string{h(back, "stop waiting", hintPrimary)}
	case d.editing != nil:
		return []string{h(m.keyName(actEdit), "keep value", hintPrimary), h(back, "discard edit", hintPlain)}
	case d.finding:
		return []string{h("enter", "done", hintPrimary), h(back, "clear find", hintPlain)}
	case d.sending && m.busy != nil:
		return []string{h(back, "cancel", hintPrimary)}
	case m.respFocus && d.cancelled > 0:
		return []string{h(m.keyName(actSend), "send again", send), h(focus, "request", hintPlain), h(back, "back", hintPlain)}
	case m.respFocus && d.exchange != nil:
		other := "headers"
		if d.headers {
			other = "body"
		}
		return []string{h(m.keyName(actHeaders), other, hintPrimary), h(focus, "request", hintPlain), h("↑↓", "scroll", hintPlain), h(back, "back", hintPlain)}
	case m.respFocus:
		return []string{h(m.keyName(actSend), "send", send), h(focus, "request", hintPlain), h(back, "back", hintPlain)}
	}
	return []string{h(m.keyName(actSend), "send", send), h(m.keyName(actEdit), "edit field", hintPlain), h(focus, "response", hintPlain), h(back, "back", hintPlain)}
}

// requestStanding is the hint bar message the request screen keeps while
// nothing newer is said: how many required fields are still empty.
func (m *Model) requestStanding() string {
	if m.screen != requestScreen || m.req == nil || m.req.editing != nil || m.req.exchange != nil || m.req.sending {
		return ""
	}
	n := len(m.requiredMissing(m.req))
	switch n {
	case 0:
		return ""
	case 1:
		return warnStyle.Render("▲ 1 required field is empty")
	}
	return warnStyle.Render(fmt.Sprintf("▲ %d required fields are empty", n))
}

// bodyChange describes a body edit for the hint bar: "1 line changed, 1
// added". The first count names lines; the rest read on from it.
func bodyChange(diff []diffLine) string {
	changed, added, removed := diffCounts(diff)
	var parts []string
	for _, c := range []struct {
		n    int
		verb string
	}{{changed, "changed"}, {added, "added"}, {removed, "removed"}} {
		if c.n == 0 {
			continue
		}
		if len(parts) == 0 {
			parts = append(parts, fmt.Sprintf("%d line%s %s", c.n, plural(c.n, "", "s"), c.verb))
		} else {
			parts = append(parts, fmt.Sprintf("%d %s", c.n, c.verb))
		}
	}
	return strings.Join(parts, ", ")
}

// prettyBody is a body as the diff compares it: JSON indented, other text
// as written.
func prettyBody(text string) string {
	var out bytes.Buffer
	if json.Indent(&out, []byte(text), "", "  ") == nil {
		return out.String()
	}
	return text
}
