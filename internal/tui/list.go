package tui

import (
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

// listState is the cursor, scroll position and filter of one place's list.
type listState struct {
	cursor, offset int
	filter         *textInput
	filtering      bool
	// page is the number of rows that fit, measured at the last draw.
	page int
}

func (l *listState) query() string {
	if l.filter == nil {
		return ""
	}
	return strings.TrimSpace(l.filter.String())
}

func (l *listState) startFilter() {
	if l.filter == nil {
		l.filter = newInput("", "type to filter")
	}
	l.filtering = true
}

func (l *listState) clearFilter() {
	l.filter, l.filtering = nil, false
	l.cursor, l.offset = 0, 0
}

// clearFind ends the find on the current list and selects its first row.
func (m *Model) clearFind() {
	m.lists[m.place].clearFilter()
	m.skipHeader(1)
}

// cursorItem counts selectable rows before the cursor, for the n/total readout.
func (l *listState) cursorItem(m *Model) int {
	src := m.source()
	n := 0
	for i := 0; i < min(l.cursor, src.n); i++ {
		if !src.header(i) {
			n++
		}
	}
	return n
}

// source is a list as the screen draws it, without building every row:
// rows are rendered one at a time, and only the ones on screen. Each row starts with a two-cell
// marker column (› on the selection, or what mark puts there) and a space;
// render draws the rest. Header rows are drawn whole, one cell in.
type source struct {
	n      int
	header func(i int) bool
	render func(i, width int, selected bool) string
	// mark is what a row shows in the marker column when it is not the
	// selection, or always, when sticky: ● unsaved, ◆ marked.
	mark  func(i int) (text string, style lipglossStyle, sticky bool)
	empty []string
}

func noHeaders(int) bool { return false }

func (m *Model) source() source {
	switch m.place {
	case endpointsPlace:
		if m.schemas {
			return m.schemaSource()
		}
		return m.endpointSource()
	case scenariosPlace:
		return m.scenarioSource()
	case historyPlace:
		return m.historySource()
	}
	return source{header: noHeaders}
}

func (m *Model) listLen() int { return m.source().n }

func (m *Model) listCount() int {
	if m.place == endpointsPlace && !m.schemas {
		return m.endpoints().count
	}
	src := m.source()
	n := 0
	for i := range src.n {
		if !src.header(i) {
			n++
		}
	}
	return n
}

func (m *Model) clampLists() {
	saved := m.place
	for t := range placeCount {
		m.place = t
		l := &m.lists[t]
		n := m.listLen()
		l.cursor = max(0, min(l.cursor, n-1))
		m.skipHeader(1)
	}
	m.place = saved
}

// skipHeader moves the cursor off a group heading in the given direction.
func (m *Model) skipHeader(dir int) {
	src := m.source()
	l := &m.lists[m.place]
	if src.n == 0 {
		l.cursor = 0
		return
	}
	for l.cursor >= 0 && l.cursor < src.n && src.header(l.cursor) {
		l.cursor += dir
	}
	if l.cursor < 0 || l.cursor >= src.n {
		l.cursor = max(0, min(l.cursor, src.n-1))
		for l.cursor >= 0 && l.cursor < src.n && src.header(l.cursor) {
			l.cursor -= dir
		}
		l.cursor = max(0, min(l.cursor, src.n-1))
	}
}

func (m *Model) navigate(id action) {
	if m.context() == "contract" {
		m.contractNavigate(id)
		return
	}
	if m.screen == requestScreen && m.req != nil {
		if m.respFocus {
			m.req.scrollResponse(id, m.pageSize())
		} else {
			m.req.moveCursor(id, m.pageSize())
		}
		return
	}
	l := &m.lists[m.place]
	page := max(1, l.page-1)
	if m.detailFocus {
		m.detailScroll += map[action]int{actUp: -1, actDown: 1, actPageDown: page, actPageUp: -page, actTop: -1 << 30, actBottom: 1 << 30}[id]
		m.detailScroll = max(0, m.detailScroll)
		return
	}
	// A new selection starts its details from the top.
	m.detailScroll = 0
	n := m.listLen()
	dir := 1
	switch id {
	case actUp:
		l.cursor--
		dir = -1
	case actDown:
		l.cursor++
	case actTop:
		l.cursor = 0
	case actBottom:
		l.cursor = n - 1
		dir = -1
	case actPageDown:
		l.cursor += page
	case actPageUp:
		l.cursor -= page
		dir = -1
	}
	l.cursor = max(0, min(l.cursor, n-1))
	m.skipHeader(dir)
}

func (m *Model) pageSize() int { return max(1, m.height-6) }

// listView draws the filter line and the visible rows, keeping the cursor
// two rows clear of either edge where it can. width counts from the cell
// inside the pane's edge, where the marker column starts. The selection is
// filled only while the list has focus; otherwise its › is muted.
func (m *Model) listView(width, height int, focused bool) []string {
	l := &m.lists[m.place]
	src := m.source()
	lines := []string{m.listHeading(width, src)}
	if m.place == historyPlace && src.n > 0 {
		lines = append(lines, quiet.Render(" "+clip(m.historyListNote(), width-1)))
	}
	// Endpoints names its count in the pane title, so the line under it is
	// only for a find, and stays blank without one.
	if m.place == endpointsPlace && !m.schemas {
		if l.query() == "" && !l.filtering {
			lines = []string{""}
		} else {
			lines = append(lines, "")
		}
	}
	rows := max(1, height-len(lines))
	l.page = rows
	if src.n == 0 {
		if l.query() == "" && !l.filtering {
			lines = []string{""}
		}
		lines = append(lines, "")
		for _, line := range src.empty {
			lines = append(lines, "  "+line)
		}
		return lines
	}
	return append(lines, m.listRows(src, width, rows, focused)...)
}

// listRows is the window of src that fits in rows, keeping the cursor two
// rows clear of either edge where it can.
func (m *Model) listRows(src source, width, rows int, focused bool) []string {
	l := &m.lists[m.place]
	l.page = rows
	l.cursor = max(0, min(l.cursor, src.n-1))
	margin := min(2, rows/4)
	if l.cursor < l.offset+margin {
		l.offset = l.cursor - margin
	}
	if l.cursor >= l.offset+rows-margin {
		l.offset = l.cursor - rows + margin + 1
	}
	l.offset = max(0, min(l.offset, src.n-rows))
	var lines []string
	for i := l.offset; i < min(src.n, l.offset+rows); i++ {
		if src.header(i) {
			lines = append(lines, " "+src.render(i, width-1, false))
			continue
		}
		selected := i == l.cursor
		lines = append(lines, markerColumn(src, i, selected, focused)+src.render(i, width-3, selected && focused))
	}
	return lines
}

// markerColumn is the first three cells of a row: › on the selection,
// accent while the list has focus and muted otherwise, or the row's own
// mark, then a space. A focused selection carries the fill from here.
func markerColumn(src source, i int, selected, focused bool) string {
	text, style := "  ", quiet
	if selected {
		text, style = "› ", quiet
		if focused {
			style = accentBold
		}
	}
	// A sticky mark (● unsaved) stands in for › only while the fill shows
	// the selection; an unfocused list keeps the › so the selection stays
	// visible.
	if src.mark != nil {
		if t, s, sticky := src.mark(i); t != "" && (!selected || sticky && focused) {
			text, style = t, s
		}
	}
	return row([]span{sp(pad(text, 2), style), plain(" ")}, 3, selected && focused)
}

// listHeading is the filter as it is typed, or what the list holds.
func (m *Model) listHeading(width int, src source) string {
	l := &m.lists[m.place]
	count := m.listCount()
	right := ""
	var left string
	switch {
	case (m.place == historyPlace || m.place == endpointsPlace && !m.schemas) && (l.filtering || l.query() != ""):
		left = accentBold.Render("/") + " " + l.filter.view(max(1, width-4), l.filtering)
	case l.filtering:
		left = accentBold.Render("/") + " " + l.filter.view(max(1, width-ansi.StringWidth(right)-16), true) + "  " + quiet.Render(fmt.Sprintf("%d match%s", count, plural(count, "", "es")))
	case l.query() != "":
		left = accent.Render("/") + " " + l.query() + "  " + quiet.Render(fmt.Sprintf("%d of %d", count, m.unfilteredCount()))
	default:
		left = quiet.Render(m.listNoun(count))
	}
	return " " + pad(left, max(1, width-ansi.StringWidth(right)-2)) + right
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func (m *Model) listNoun(n int) string {
	nouns := [placeCount][2]string{endpointsPlace: {"endpoint", "endpoints"}, historyPlace: {"run", "runs"}, scenariosPlace: {"scenario", "scenarios"}}
	noun := nouns[m.place]
	if m.place == endpointsPlace && m.schemas {
		noun = [2]string{"schema", "schemas"}
	}
	text := strconv.Itoa(n) + " " + noun[1]
	if n == 1 {
		text = "1 " + noun[0]
	}
	return text
}

func (m *Model) unfilteredCount() int {
	switch m.place {
	case endpointsPlace:
		if m.schemas {
			n := 0
			for _, s := range m.data.specs {
				n += len(s.Schemas)
			}
			return n
		}
		n := 0
		for _, s := range m.data.specs {
			n += len(s.Endpoints)
		}
		return n
	case scenariosPlace:
		return len(m.data.scenarios)
	case historyPlace:
		return len(m.history)
	}
	return len(m.data.snapshot.Environments)
}

func matches(query string, fields ...string) bool {
	if query == "" {
		return true
	}
	q := strings.ToLower(query)
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), q) {
			return true
		}
	}
	return false
}

// epKind is what one row of the Endpoints list holds.
type epKind int

const (
	// sourceRow names a source when there are several, and heads the saved
	// requests that follow no endpoint.
	sourceRow epKind = iota
	tagRow
	endpointRow
	// caseRow is a saved request, listed under its endpoint.
	caseRow
)

type epRow struct {
	kind epKind
	// text is a heading's name; where is a source heading's location.
	text, where string
	// match indexes matches: the endpoint, or a saved request's endpoint.
	match int
	// c indexes the saved requests in data.cases.
	c int
}

// endpointCache holds the Endpoints rows until the find, the specifications
// or the saved requests change. Filtering runs once per keystroke, never once
// per frame.
type endpointCache struct {
	valid   bool
	specGen int
	caseGen int
	query   string
	matches []project.EndpointMatch
	rows    []epRow
	// count is the endpoints listed, each once however many tags it has.
	count int
	// several is true when more than one source is listed.
	several   bool
	pathWidth int
	// noted marks the endpoints the importer left notes about.
	noted map[string]bool
}

var httpMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "TRACE"}

// splitVerb reads a find that starts with an HTTP method as that method and
// whatever follows it: "delete" finds DELETE endpoints, "get pets" the GET
// endpoints matching pets.
func splitVerb(q string) (method, rest string) {
	word, rest, _ := strings.Cut(q, " ")
	for _, v := range httpMethods {
		if strings.EqualFold(word, v) {
			return v, strings.TrimSpace(rest)
		}
	}
	return "", q
}

func (m *Model) endpoints() *endpointCache {
	c := &m.epCache
	q := m.lists[endpointsPlace].query()
	if c.valid && c.specGen == m.data.specGen && c.caseGen == m.data.caseGen && c.query == q {
		return c
	}
	noted := c.noted
	if noted == nil || c.specGen != m.data.specGen {
		noted = m.notedEndpoints()
	}
	*c = endpointCache{valid: true, specGen: m.data.specGen, caseGen: m.data.caseGen, query: q, noted: noted, several: len(m.data.specs) > 1}
	method, text := splitVerb(q)
	byEndpoint := map[string][]int{}
	var loose []int
	for i, saved := range m.data.cases {
		if _, ok := m.data.endpoints[saved.Request.EndpointID]; ok {
			byEndpoint[saved.Request.EndpointID] = append(byEndpoint[saved.Request.EndpointID], i)
		} else {
			loose = append(loose, i)
		}
	}
	seen := map[string]bool{}
	for i := range m.data.specs {
		s := m.data.specs[i]
		tagged := hasTags(s)
		found := project.SearchEndpoints([]project.Specification{s}, project.EndpointQuery{Query: text, Method: method, GroupByTag: tagged})
		// A find also matches saved requests by name, listing their endpoint;
		// with none saved there is nothing more to look through.
		if text != "" && len(byEndpoint) > 0 {
			listed := map[string]bool{}
			for _, f := range found {
				listed[f.ID] = true
			}
			for _, f := range project.SearchEndpoints([]project.Specification{s}, project.EndpointQuery{Method: method, GroupByTag: tagged}) {
				for _, ci := range byEndpoint[f.ID] {
					if !listed[f.ID] && matches(text, m.data.cases[ci].Name) {
						found = append(found, f)
						break
					}
				}
			}
			sort.SliceStable(found, func(a, b int) bool { return found[a].Group < found[b].Group })
		}
		if len(found) == 0 {
			continue
		}
		if tagged {
			sort.SliceStable(found, func(a, b int) bool { return found[a].Group != untagged && found[b].Group == untagged })
		}
		if q == "" {
			// Operations on one path read in the usual order: GET, POST,
			// PUT, PATCH, DELETE, then the rest.
			for start := 0; start < len(found); {
				end := start + 1
				for end < len(found) && found[end].Group == found[start].Group && found[end].Path == found[start].Path {
					end++
				}
				run := found[start:end]
				sort.SliceStable(run, func(a, b int) bool { return methodRank(run[a].Method) < methodRank(run[b].Method) })
				start = end
			}
		}
		if c.several {
			if len(c.rows) > 0 {
				c.rows = append(c.rows, epRow{kind: tagRow})
			}
			c.rows = append(c.rows, epRow{kind: sourceRow, text: m.moduleName(s.ModuleID), where: m.sourcePlace(s.Location)})
		}
		group := "\x00"
		for _, f := range found {
			if tagged && f.Group != group {
				// A blank row sets each tag's group apart from the one above.
				if group != "\x00" {
					c.rows = append(c.rows, epRow{kind: tagRow})
				}
				group = f.Group
				name := group
				if name == untagged {
					name = "(no tag)"
				}
				c.rows = append(c.rows, epRow{kind: tagRow, text: name})
			}
			at := len(c.matches)
			c.rows = append(c.rows, epRow{kind: endpointRow, match: at})
			for _, ci := range byEndpoint[f.ID] {
				if text == "" || matches(text, m.data.cases[ci].Name) {
					c.rows = append(c.rows, epRow{kind: caseRow, match: at, c: ci})
				}
			}
			c.matches = append(c.matches, f)
			c.pathWidth = max(c.pathWidth, cellWidth(f.Path))
			if !seen[f.ID] {
				seen[f.ID] = true
				c.count++
			}
		}
	}
	var shown []epRow
	for _, ci := range loose {
		saved := m.data.cases[ci]
		verb, path := m.caseRoute(saved.Request)
		if (method == "" || method == verb) && (text == "" || matches(text, saved.Name, path)) {
			shown = append(shown, epRow{kind: caseRow, match: -1, c: ci})
		}
	}
	if len(shown) > 0 {
		if len(c.rows) > 0 {
			c.rows = append(c.rows, epRow{kind: tagRow})
		}
		c.rows = append(c.rows, epRow{kind: sourceRow, text: "Without an endpoint"})
		c.rows = append(c.rows, shown...)
	}
	return c
}

// untagged is the group SearchEndpoints puts endpoints without a tag in.
const untagged = "Untagged"

// hasTags is true when any endpoint of s has a tag, so its list is grouped.
func hasTags(s project.Specification) bool {
	for _, e := range s.Endpoints {
		switch tags := e.Operation["tags"].(type) {
		case []any:
			if len(tags) > 0 {
				return true
			}
		case []string:
			if len(tags) > 0 {
				return true
			}
		}
	}
	return false
}

// sourcePlace shows where a source came from: a URL without its scheme, or
// a file relative to the project when it is inside it.
func (m *Model) sourcePlace(location string) string {
	if strings.Contains(location, "://") {
		return shortURL(location)
	}
	if rel, err := filepath.Rel(m.root, location); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return filepath.Base(location)
}

// notedEndpoints marks every endpoint the importer left a note about, other
// than the note every source carries.
func (m *Model) notedEndpoints() map[string]bool {
	out := map[string]bool{}
	for _, s := range m.data.specs {
		var notes []string
		for _, d := range s.Diagnostics {
			if d != inspectionNote {
				notes = append(notes, d)
			}
		}
		if len(notes) == 0 {
			continue
		}
		for _, e := range s.Endpoints {
			if len(endpointNotes(notes, e)) > 0 {
				out[e.ID] = true
			}
		}
	}
	return out
}

// endpointNotes keeps the importer notes about one endpoint.
func endpointNotes(diagnostics []string, e project.Endpoint) []string {
	var out []string
	for _, d := range relevantNotes(diagnostics, "/paths/"+e.Path+"/"+strings.ToLower(e.Method)+"/", "operation: "+e.Path+" "+e.Method) {
		if d != inspectionNote {
			out = append(out, d)
		}
	}
	return out
}

func (m *Model) selectedRow() (epRow, bool) {
	if m.schemas {
		return epRow{}, false
	}
	c := m.endpoints()
	l := m.lists[endpointsPlace]
	if l.cursor < 0 || l.cursor >= len(c.rows) {
		return epRow{}, false
	}
	return c.rows[l.cursor], true
}

func (m *Model) selectedEndpoint() (project.EndpointMatch, bool) {
	r, ok := m.selectedRow()
	if !ok || r.kind != endpointRow {
		return project.EndpointMatch{}, false
	}
	return m.epCache.matches[r.match], true
}

// selectedCase is the saved request selected under its endpoint.
func (m *Model) selectedCase() (project.CaseResource, bool) {
	r, ok := m.selectedRow()
	if !ok || r.kind != caseRow {
		return project.CaseResource{}, false
	}
	return m.data.cases[r.c], true
}

// selectCase moves the cursor to a saved request's row.
func (m *Model) selectCase(id string) {
	m.schemas = false
	for i, r := range m.endpoints().rows {
		if r.kind == caseRow && m.data.cases[r.c].ID == id {
			m.lists[endpointsPlace].cursor = i
			return
		}
	}
}

func (m *Model) endpointSource() source {
	c := m.endpoints()
	src := source{n: len(c.rows), header: func(i int) bool { return c.rows[i].kind == sourceRow || c.rows[i].kind == tagRow }}
	src.render = func(i, width int, selected bool) string {
		r := c.rows[i]
		switch r.kind {
		case sourceRow:
			spans := []span{sp(r.text, bold)}
			if r.where != "" {
				spans = append(spans, plain("  "), sp(r.where, quiet))
			}
			return row(spans, width, false)
		case tagRow:
			if c.several {
				return row([]span{sp("  "+r.text, quiet)}, width, false)
			}
			return row([]span{sp(r.text, quiet)}, width, false)
		case caseRow:
			return m.caseRow(m.data.cases[r.c], r.match < 0, width, selected)
		}
		e := c.matches[r.match]
		pathWidth := endpointPathWidth(width, c.pathWidth)
		path := clip(e.Path, pathWidth)
		verb, pathStyle, summary := methodStyle(e.Method), lipglossPlain, []span{sp(e.Summary, quiet)}
		if deprecated, _ := e.Operation["deprecated"].(bool); deprecated {
			verb, pathStyle = verb.Faint(true), faint
			summary = []span{sp("deprecated · "+e.Summary, faint.Strikethrough(true))}
		} else if c.noted[e.ID] {
			summary = []span{sp("▲ "+e.Summary, warnStyle)}
		}
		spans := []span{sp(pad(e.Method, 7), verb), plain(" ")}
		spans = append(spans, styledPathSpans(path, pathStyle)...)
		spans = append(spans, plain(strings.Repeat(" ", pathWidth-ansi.StringWidth(path)+1)))
		return row(append(spans, summary...), width, selected)
	}
	src.mark = func(i int) (string, lipglossStyle, bool) {
		if r := c.rows[i]; r.kind == caseRow {
			if d := m.drafts["case:"+m.data.cases[r.c].ID]; d != nil && d.dirty() {
				// S13: edits not yet written are marked in the marker column.
				return "●", warnStyle, true
			}
		}
		return "", lipglossPlain, false
	}
	switch {
	case len(m.data.specs) == 0 && len(m.data.cases) == 0:
		src.empty = m.noEndpoints()
	case m.lists[endpointsPlace].query() != "":
		src.empty = []string{"No endpoints match “" + m.lists[endpointsPlace].query() + "”.", quiet.Render(fmt.Sprintf("esc clears the find and shows all %d.", m.unfilteredCount()))}
	default:
		src.empty = m.noMatch()
	}
	return src
}

// caseRow is a saved request under its endpoint, indented past the method
// column, with its last result at the right edge. One that follows no
// endpoint shows its own method instead.
func (m *Model) caseRow(c project.CaseResource, loose bool, width int, selected bool) string {
	tag, tagStyle := m.lastResult(c.ID)
	if d := m.drafts["case:"+c.ID]; d != nil && d.dirty() {
		// S13: edits not yet written are marked in the tag, and with ● in
		// the marker column.
		tag, tagStyle = "unsaved", warnStyle
	}
	lead := []span{plain(strings.Repeat(" ", 8))}
	if loose {
		// Its method fills the gutter, so the marker joins the tag.
		verb, _ := m.caseRoute(c.Request)
		lead = []span{sp(pad(verb, 7), methodStyle(verb)), plain(" ")}
		if tag == "unsaved" {
			tag = "● unsaved"
		}
	}
	used := 0
	for _, s := range lead {
		used += ansi.StringWidth(s.text)
	}
	room := width - used - ansi.StringWidth(tag) - 2
	name := clip(c.Name, max(1, room))
	fill := max(2, width-used-ansi.StringWidth(name)-ansi.StringWidth(tag))
	return row(append(lead, plain(name), plain(strings.Repeat(" ", fill)), sp(tag, tagStyle)), width, selected)
}

// cellWidth is how many terminal cells s takes, without the grapheme walk
// for plain ASCII, which paths almost always are: a find measures every
// match on each keystroke.
func cellWidth(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 || s[i] < 0x20 {
			return ansi.StringWidth(s)
		}
	}
	return len(s)
}

// methodRank orders the methods of one path as people list them.
func methodRank(method string) int {
	for i, m := range []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "TRACE"} {
		if strings.EqualFold(method, m) {
			return i
		}
	}
	return 99
}

// endpointPathWidth is the path column of an endpoint row: 20 cells up to
// the width of a full-screen list at 80 columns, the longest paths cut at
// the right; wider lists give longer paths the extra room, and a narrower
// row shrinks it.
func endpointPathWidth(width, longest int) int {
	const reference, row = 20, 74
	column := reference + max(0, min(longest-reference, width-row))
	return max(8, min(column, width-8-12))
}

// lastResult is how a saved request last went: ✓ and when, ✕ and the checks
// that failed, or not run.
func (m *Model) lastResult(id string) (string, lipglossStyle) {
	r, ok := m.data.caseRuns[id]
	switch {
	case !ok:
		return "not run", quiet
	case failedChecks(r.Response.Checks) > 0:
		n := failedChecks(r.Response.Checks)
		return fmt.Sprintf("✕ %d check%s", n, plural(n, "", "s")), badStyle
	case r.Outcome == "failed":
		return "✕ failed", badStyle
	}
	return "✓ " + ago(r.StartedAt, m.clock()), okStyle
}

func failedChecks(checks []project.CheckResult) int {
	n := 0
	for _, c := range checks {
		if c.Outcome == "failed" {
			n++
		}
	}
	return n
}

// noEndpoints is Endpoints before any spec is imported: one action, import,
// which enter picks.
func (m *Model) noEndpoints() []string {
	lines := []string{bold.Render("No endpoints yet"), "",
		accent.Render("› ") + bold.Render("Import an API spec"),
		"  " + quiet.Render("Swagger UI, OpenAPI, Postman or file")}
	if m.data.activeEnv == "" {
		lines = append(lines, "", quiet.Render("Nothing is sent anywhere until you"), quiet.Render("choose an environment."))
	}
	return lines
}

func (m *Model) noMatch() []string {
	if q := m.lists[m.place].query(); q != "" {
		return []string{"Nothing matches “" + q + "”.", "", hint("esc", "clear the filter")}
	}
	return []string{"Nothing here yet."}
}

// styledPathSpans sets a path in base with its template parameters in the
// accent colour.
func styledPathSpans(path string, base lipglossStyle) []span {
	locs := pathParam.FindAllStringIndex(path, -1)
	var out []span
	last := 0
	for _, loc := range locs {
		out = append(out, sp(path[last:loc[0]], base), sp(path[loc[0]:loc[1]], accent))
		last = loc[1]
	}
	return append(out, sp(path[last:], base))
}

func pathSpans(path string) []span { return styledPathSpans(path, lipglossPlain) }

type schemaRow struct {
	spec   *project.Specification
	schema project.Schema
}

type schemaCache struct {
	valid   bool
	specGen int
	query   string
	rows    []schemaRow
}

func (m *Model) schemaRows() []schemaRow {
	c := &m.schemaCache
	q := m.lists[endpointsPlace].query()
	if c.valid && c.specGen == m.data.specGen && c.query == q {
		return c.rows
	}
	*c = schemaCache{valid: true, specGen: m.data.specGen, query: q}
	for i := range m.data.specs {
		s := &m.data.specs[i]
		for _, schema := range s.Schemas {
			if matches(q, schema.Name) {
				c.rows = append(c.rows, schemaRow{s, schema})
			}
		}
	}
	return c.rows
}

func (m *Model) schemaSource() source {
	rows := m.schemaRows()
	nameWidth := 0
	for _, r := range rows {
		nameWidth = max(nameWidth, ansi.StringWidth(r.schema.Name))
	}
	nameWidth = min(nameWidth, 28)
	src := source{n: len(rows), header: noHeaders}
	src.render = func(i, width int, selected bool) string {
		r := rows[i]
		spans := []span{sp(pad(r.schema.Name, nameWidth), bold), plain("  ")}
		if def := object(r.schema.Definition); def != nil {
			spans = append(spans, sp(typeLabel(def, func(map[string]any) string { return "" }), quiet))
		}
		notes := 0
		for _, d := range relevantNotes(r.spec.Diagnostics, "/schemas/"+r.schema.Name+"/", "/definitions/"+r.schema.Name+"/") {
			if strings.HasPrefix(d, unsupportedNote) {
				notes++
			}
		}
		if notes > 0 {
			spans = append(spans, sp(fmt.Sprintf(" · ▲ %d part%s not validated", notes, plural(notes, "", "s")), warnStyle))
		} else if n := usedByCount(m.schemaUses(r.spec)[r.schema.Name]); n > 0 {
			spans = append(spans, sp(fmt.Sprintf(" · used by %d operation%s", n, plural(n, "", "s")), quiet))
		}
		if len(m.data.specs) > 1 {
			spans = append(spans, plain("  "), sp(m.moduleName(r.spec.ModuleID), quiet))
		}
		return row(spans, width, selected)
	}
	src.empty = []string{"No schemas."}
	if len(m.data.specs) == 0 {
		src.empty = []string{"No API imported yet.", "", hint(m.keyName(actImport), "import an OpenAPI, Swagger or Postman spec")}
	} else if m.lists[endpointsPlace].query() != "" {
		src.empty = m.noMatch()
	}
	return src
}

// caseRoute shows a saved request by the contract endpoint it follows.
func (m *Model) caseRoute(d project.RequestDraft) (string, string) {
	method, path := d.Method, d.URL
	if e, ok := m.data.endpoints[d.EndpointID]; ok {
		method = e.Method
		if path == "" {
			path = e.Path
		}
	}
	if method == "" {
		method = "GET"
	}
	return strings.ToUpper(method), path
}

func (m *Model) filteredScenarios() []project.ScenarioResource {
	q := m.lists[scenariosPlace].query()
	var out []project.ScenarioResource
	for _, s := range m.data.scenarios {
		if matches(q, s.Name) {
			out = append(out, s)
		}
	}
	return out
}

func (m *Model) scenarioSource() source {
	items := m.filteredScenarios()
	src := source{n: len(items), header: noHeaders}
	// The result column follows the step count, so on a narrow screen it
	// moves left rather than off the edge (N8).
	src.render = func(i, width int, selected bool) string {
		s := items[i]
		steps := fmt.Sprintf("%d step%s", len(s.Steps), plural(len(s.Steps), "", "s"))
		nameW := min(32, max(16, width-40))
		return row([]span{sp(pad(clip(s.Name, nameW-2), nameW), bold), sp(pad(steps, 11), quiet), m.scenarioResult(s)}, width, selected)
	}
	src.empty = m.noMatch()
	if len(m.data.scenarios) == 0 {
		src.empty = []string{accent.Render("› ") + bold.Render("New scenario…"), "", "No scenarios yet",
			quiet.Render("A scenario runs saved requests in order and passes values between them.")}
	}
	return src
}

func (m *Model) filteredRuns() []project.Run {
	q := strings.ToLower(m.lists[historyPlace].query())
	if q == "" {
		return m.history
	}
	_, statusErr := strconv.Atoi(q)
	statusQuery := len(q) == 3 && (statusErr == nil || q[0] >= '1' && q[0] <= '9' && q[1:] == "xx")
	var out []project.Run
	for _, r := range m.history {
		if statusQuery {
			status := r.Response.Status
			if q == strconv.Itoa(status) || q == fmt.Sprintf("%dxx", status/100) {
				out = append(out, r)
			}
			continue
		}
		method, path := runRoute(r)
		if matches(q, r.ID, method+" "+path, r.Outcome,
			m.envName(r.Environment), r.Environment, m.scenarioName(r.ScenarioID)) {
			out = append(out, r)
		}
	}
	return out
}

func runRoute(r project.Run) (string, string) {
	if r.Route != "" {
		return r.Request.Method, r.Route
	}
	method, destination := r.Request.Method, r.Request.Destination
	if method == "" {
		method, destination = r.Response.Method, r.Response.Destination
	}
	if u, err := url.Parse(destination); err == nil && u.IsAbs() {
		destination = u.EscapedPath()
		if destination == "" {
			destination = "/"
		}
	}
	return method, destination
}

// historyRows inserts a heading at the start of each nonempty group, with a
// blank row before Recent when pinned runs come first.
func (m *Model) historyRows() ([]project.Run, map[int]string) {
	items := m.filteredRuns()
	headings := map[int]string{}
	l := m.lists[historyPlace]
	if len(items) == 0 || l.filtering || l.query() != "" {
		return items, headings
	}
	pinned := sort.Search(len(items), func(i int) bool { return !items[i].Pinned })
	if pinned > 0 {
		headings[0] = "Pinned"
	}
	if pinned < len(items) {
		i := 0
		if pinned > 0 {
			headings[pinned+1] = ""
			i = pinned + 2
		}
		headings[i] = "Recent"
	}
	return items, headings
}

func runRowIndex(i int, headings map[int]string) int {
	index := i
	for at := range headings {
		if at <= i {
			index--
		}
	}
	return index
}

func (m *Model) historyListNote() string {
	l := m.lists[historyPlace]
	switch {
	case l.filtering || l.query() != "":
		return "Matches endpoint, status or environment, e.g. orders, 5xx, production."
	case len(m.marked) == 2:
		return "2 marked. Enter compares them."
	case len(m.marked) == 1:
		return "1 marked. Mark another run to compare."
	default:
		return "Enter opens a run. Space marks two runs to compare."
	}
}

// historySource lists runs as RunRows: status, method, path, environment and
// when, the path taking whatever the other columns leave.
func (m *Model) historySource() source {
	items, headings := m.historyRows()
	src := source{n: len(items) + len(headings), header: func(i int) bool { _, ok := headings[i]; return ok }}
	src.render = func(i, width int, selected bool) string {
		if _, ok := headings[i]; ok {
			return quiet.Render(headings[i])
		}
		r := items[runRowIndex(i, headings)]
		method, path := runRoute(r)
		code := r.Response.Status
		status, tone := "✕ ---", badStyle
		switch {
		case code != 0:
			glyph := "✓"
			if code >= 400 {
				glyph = "✕"
			}
			status, tone = fmt.Sprintf("%s %d", glyph, code), statusStyle(code)
		case skipped(r.Outcome):
			status, tone = "– ---", quiet
		case passed(r.Outcome):
			status, tone = "✓ ---", okStyle
		}
		const envWidth, whenWidth = 12, 16
		pathWidth := max(1, width-6-1-7-1-1-envWidth-1-whenWidth-1)
		pathStyle := lipglossPlain
		if selected {
			pathStyle = bold
		}
		spans := []span{sp(pad(status, 6), tone.Bold(true)), plain(" ")}
		if r.ScenarioID != "" {
			// A scenario run names its scenario across the method and path.
			spans = append(spans, sp(pad(clip("scenario "+m.scenarioName(r.ScenarioID), 8+pathWidth), 8+pathWidth), pathStyle))
		} else {
			spans = append(spans, sp(pad(method, 7), methodStyle(method)), plain(" "), sp(pad(clip(path, pathWidth), pathWidth), pathStyle))
		}
		spans = append(spans, plain(" "), sp(pad(clip(m.envName(r.Environment), envWidth), envWidth), quiet),
			plain(" "), sp(runTime(r.StartedAt, m.clock()), quiet))
		return row(spans, width, selected)
	}
	src.mark = func(i int) (string, lipglossStyle, bool) {
		if _, ok := headings[i]; !ok && slices.Contains(m.marked, items[runRowIndex(i, headings)].ID) {
			return "◆", accentBold, true
		}
		return "", lipglossPlain, false
	}
	switch q := m.lists[historyPlace].query(); {
	case q != "":
		src.empty = []string{"No runs match " + q, quiet.Render("Find looks at endpoint, status and environment.")}
	default:
		src.empty = []string{bold.Render("No runs yet"), quiet.Render("Every request you send is kept here with its response."), quiet.Render("Send one from 1 Endpoints.")}
	}
	return src
}

// passed is true for the outcomes that mean a run went as it should.
func passed(outcome string) bool {
	switch outcome {
	case "passed", "succeeded", "success", "completed":
		return true
	}
	return false
}

func outcomeStyle(outcome string) lipglossStyle {
	switch {
	case passed(outcome):
		return okStyle
	case skipped(outcome):
		return quiet
	}
	return badStyle
}

// skipped is true for the outcomes of runs that never finished sending.
func skipped(outcome string) bool { return outcome == "cancelled" || outcome == "skipped" }

// shortURL drops the scheme; the host and path are what tell runs apart.
func shortURL(raw string) string {
	raw = strings.TrimPrefix(strings.TrimPrefix(raw, "https://"), "http://")
	return raw
}

func (m *Model) scenarioName(id string) string {
	for _, s := range m.data.scenarios {
		if s.ID == id {
			return s.Name
		}
	}
	return id
}

func (m *Model) selectedScenario() (project.ScenarioResource, bool) {
	items := m.filteredScenarios()
	if len(items) == 0 {
		return project.ScenarioResource{}, false
	}
	return items[min(m.lists[scenariosPlace].cursor, len(items)-1)], true
}

func (m *Model) selectedRun() (project.Run, bool) {
	items, headings := m.historyRows()
	i := runRowIndex(m.lists[historyPlace].cursor, headings)
	if i < 0 || i >= len(items) {
		return project.Run{}, false
	}
	return items[i], true
}

func (m *Model) selectedSchema() (schemaRow, bool) {
	rows := m.schemaRows()
	if len(rows) == 0 {
		return schemaRow{}, false
	}
	return rows[min(m.lists[endpointsPlace].cursor, len(rows)-1)], true
}
