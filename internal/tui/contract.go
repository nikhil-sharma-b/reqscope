package tui

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

// The contract viewer reads one operation or one named schema in full, in a
// single pane over the whole body. Nested schemas expand in place with enter;
// a named schema opens on its own page with →, and esc steps back through
// the pages to where the person came from, with their row still selected.

// contractPage is one page of the viewer. It names what it shows rather
// than holding it, so a reload never leaves it showing stale contract.
type contractPage struct {
	sourceID   string
	endpointID string
	schema     string
	// back names what esc returns to, for the hint bar.
	back   string
	open   map[string]bool
	cursor int
	scroll int
	rows   []cRow
	built  bool
	gen    int
	width  int
}

// cRow is one line of a page. Rows with a key expand and collapse; rows
// with a ref open that named schema.
type cRow struct {
	depth int
	spans []span
	key   string
	open  bool
	ref   string
	pick  bool
}

// openContractPage shows p, on top of the open pages when push is set or
// as the only page otherwise.
func (m *Model) openContractPage(p *contractPage, push bool) {
	p.open = map[string]bool{}
	p.cursor = -1
	if !push {
		m.contract = nil
	}
	m.contract = append(m.contract, p)
	m.screen = contractScreen
}

// openEndpointContract opens the contract of an endpoint from Endpoints.
func (m *Model) openEndpointContract(e project.EndpointMatch) {
	m.openContractPage(&contractPage{sourceID: e.SourceID, endpointID: e.ID, back: placeNames[endpointsPlace]}, false)
}

// openSchemaPage opens a named schema from the schemas list.
func (m *Model) openSchemaPage(r schemaRow) {
	m.openContractPage(&contractPage{sourceID: r.spec.ID, schema: r.schema.Name, back: "Schemas"}, false)
}

func (m *Model) contractPage() *contractPage {
	if len(m.contract) == 0 {
		return nil
	}
	return m.contract[len(m.contract)-1]
}

// closeContractPage steps back one page, and out of the viewer after the
// first.
func (m *Model) closeContractPage() {
	if len(m.contract) > 0 {
		m.contract = m.contract[:len(m.contract)-1]
	}
	if len(m.contract) == 0 {
		m.screen = browseScreen
	}
}

func (p *contractPage) endpoint(m *Model) (project.Endpoint, bool) {
	if s := m.specByID(p.sourceID); s != nil {
		for _, e := range s.Endpoints {
			if e.ID == p.endpointID {
				return e, true
			}
		}
	}
	return project.Endpoint{}, false
}

// name is how the page is spoken of: the endpoint or the schema name.
func (p *contractPage) name(m *Model) string {
	if p.schema != "" {
		return p.schema
	}
	if e, ok := p.endpoint(m); ok {
		return e.Method + " " + e.Path
	}
	return "Contract"
}

func (m *Model) contractTitle(p *contractPage) string {
	if p.schema == "" {
		return p.name(m) + " · contract"
	}
	if len(m.contract) > 1 {
		return p.schema + "  ← " + m.contract[len(m.contract)-2].name(m)
	}
	return p.schema
}

// pageRows builds the page's rows once per change to what is expanded or
// to the contract itself.
func (m *Model) pageRows(p *contractPage, width int) []cRow {
	if p.built && p.gen == m.data.specGen && p.width == width {
		return p.rows
	}
	spec := m.specByID(p.sourceID)
	b := &contractBuilder{m: m, page: p}
	switch {
	case spec == nil:
		b.line(0, sp("This API is no longer in the project.", quiet))
	case p.schema != "":
		b.idx = m.schemaIndex(spec)
		b.schemaPage(spec, width)
	default:
		b.idx = m.schemaIndex(spec)
		if e, ok := p.endpoint(m); ok {
			b.operation(spec, e, width)
		} else {
			b.line(0, sp("This endpoint is no longer in the contract.", quiet))
		}
	}
	p.rows, p.built, p.gen, p.width = b.rows, true, m.data.specGen, width
	if p.cursor < 0 || p.cursor >= len(p.rows) || !p.rows[p.cursor].pick {
		p.cursor = p.nextPick(-1, 1)
	}
	return p.rows
}

// nextPick is the next selectable row from i in direction dir, or i when
// there is none.
func (p *contractPage) nextPick(i, dir int) int {
	for j := i + dir; j >= 0 && j < len(p.rows); j += dir {
		if p.rows[j].pick {
			return j
		}
	}
	if i < 0 {
		return 0
	}
	return i
}

func (p *contractPage) current() (cRow, bool) {
	if p.cursor < 0 || p.cursor >= len(p.rows) {
		return cRow{}, false
	}
	return p.rows[p.cursor], true
}

// contractView draws the page on show as one pane, keeping the selected
// row in view and the position in the title.
func (m *Model) contractView(width, height int) []string {
	p := m.contractPage()
	inner, rowsHigh := width-4, height-2
	rows := m.pageRows(p, inner-1)
	if p.cursor >= 0 && p.cursor < len(rows) {
		margin := min(2, rowsHigh/4)
		if p.cursor < p.scroll+margin {
			p.scroll = p.cursor - margin
		}
		if p.cursor >= p.scroll+rowsHigh-margin {
			p.scroll = p.cursor - rowsHigh + margin + 1
		}
	}
	p.scroll = max(0, min(p.scroll, len(rows)-rowsHigh))
	var lines []string
	for i := p.scroll; i < min(len(rows), p.scroll+rowsHigh); i++ {
		r := rows[i]
		selected := i == p.cursor && r.pick
		gutter := " "
		if selected {
			gutter = accent.Render("›")
		}
		var spans []span
		if r.depth > 0 {
			spans = append(spans, sp(strings.Repeat("│ ", r.depth), quiet))
		}
		if r.key != "" {
			marker := "▸ "
			if r.open {
				marker = "▾ "
			}
			spans = append(spans, sp(marker, accent))
		}
		lines = append(lines, gutter+row(append(spans, r.spans...), inner-1, selected))
	}
	return drawPane(pane{title: m.contractTitle(p), lines: lines, scroll: scrollInfo{p.scroll, rowsHigh, len(rows)}, focused: true}, width, height)
}

// contractNavigate moves between the rows a person can act on, and scrolls
// past the last of them to the end of the page.
func (m *Model) contractNavigate(id action) {
	p := m.contractPage()
	if p == nil {
		return
	}
	// Keys can arrive before the page is first drawn.
	m.pageRows(p, max(1, m.width-5))
	page := max(1, m.height-8)
	switch id {
	case actUp:
		if next := p.nextPick(p.cursor, -1); next != p.cursor {
			p.cursor = next
		} else {
			p.scroll = max(0, p.scroll-1)
		}
	case actDown:
		if next := p.nextPick(p.cursor, 1); next != p.cursor {
			p.cursor = next
		} else {
			p.scroll++
		}
	case actTop:
		p.cursor, p.scroll = p.nextPick(-1, 1), 0
	case actBottom:
		p.cursor, p.scroll = p.nextPick(len(p.rows), -1), len(p.rows)
	case actPageDown, actPageUp:
		dir := 1
		if id == actPageUp {
			dir = -1
		}
		for range page {
			p.cursor = p.nextPick(p.cursor, dir)
		}
		p.scroll += dir * page
	}
}

// contractAction runs enter and → on the selected row.
func (m *Model) contractAction(id action) (bool, tea.Cmd) {
	p := m.contractPage()
	if p == nil || m.screen != contractScreen {
		return false, nil
	}
	r, ok := p.current()
	switch id {
	case actExpand:
		switch {
		case ok && r.key != "":
			p.open[r.key] = !r.open
			p.built = false
		case ok && r.ref != "":
			m.followRef(p, r.ref)
		default:
			m.say("Only rows marked ▸ expand")
		}
	case actFollowRef:
		if ok && r.ref != "" {
			m.followRef(p, r.ref)
		} else {
			m.say("Only a named schema (Name →) opens")
		}
	default:
		return false, nil
	}
	return true, nil
}

func (m *Model) followRef(from *contractPage, name string) {
	m.openContractPage(&contractPage{sourceID: from.sourceID, schema: name, back: from.name(m)}, true)
}

// contractHints follow the selected row: enter when it expands, → when it
// names a schema, then the way back.
func (m *Model) contractHints() []string {
	p := m.contractPage()
	var hints []string
	if r, ok := p.current(); ok && r.key != "" {
		label := "expand"
		if r.open {
			label = "collapse"
		}
		hints = append(hints, m.hint(m.keyName(actExpand), label, hintPrimary))
		if r.ref != "" {
			hints = append(hints, m.hint(displayKey(m.keyName(actFollowRef)), "open "+r.ref, hintPlain))
		}
	} else if ok && r.ref != "" {
		hints = append(hints, m.hint(displayKey(m.keyName(actFollowRef)), "open "+r.ref, hintPrimary))
	}
	back := p.back
	hints = append(hints, m.hint("esc", "back to "+back, hintPlain))
	if len(hints) < 3 && len(p.rows) > max(1, m.height-5) {
		hints = append(hints, m.hint("↑↓", "scroll", hintPlain))
	}
	return hints
}

// contractBuilder lays out a page's rows.
type contractBuilder struct {
	m    *Model
	page *contractPage
	idx  *schemaIndex
	rows []cRow
}

// name is the named schema s is a copy of, except the page's own schema,
// which would only open itself.
func (b *contractBuilder) name(s map[string]any) string {
	if n := b.idx.name(s); n != b.page.schema {
		return n
	}
	return ""
}

func (b *contractBuilder) line(depth int, spans ...span) {
	b.rows = append(b.rows, cRow{depth: depth, spans: spans})
}

func (b *contractBuilder) pick(depth int, spans ...span) {
	b.rows = append(b.rows, cRow{depth: depth, spans: spans, pick: true})
}

func (b *contractBuilder) blank() { b.line(0) }

func (b *contractBuilder) section(title string) {
	b.blank()
	b.line(0, sp(title, accentBold))
}

func (b *contractBuilder) text(text string, style lipglossStyle, width int) {
	for _, line := range wrap(b.m.credentials.Sanitize(text), width) {
		b.line(0, sp(line, style))
	}
}

// isOpen is whether a row is expanded: as the person left it, or as it
// starts.
func (b *contractBuilder) isOpen(key string, start bool) bool {
	if v, ok := b.page.open[key]; ok {
		return v
	}
	return start
}

// notValidated is the banner for parts of a contract Reqscope shows but
// does not check.
func (b *contractBuilder) notValidated(notes []string, width int) {
	n := 0
	for _, d := range notes {
		if strings.HasPrefix(d, unsupportedNote) {
			n++
		}
	}
	if n > 0 {
		b.blank()
		b.line(0, sp(fmt.Sprintf("▲ %d part%s of this contract %s not validated. Requests still send as written;", n, plural(n, "", "s"), plural(n, "is", "are")), warnStyle))
		b.line(0, sp("  responses are not checked in those parts.", warnStyle))
	}
}

// operation lays out an endpoint's contract in the order a request is
// read: who it is, what is not validated, where it goes, then its inputs
// and responses.
func (b *contractBuilder) operation(spec *project.Specification, e project.Endpoint, width int) {
	op := e.Operation
	if summary, _ := op["summary"].(string); summary != "" {
		b.text(summary, bold, width)
	}
	if desc, _ := op["description"].(string); strings.TrimSpace(desc) != "" {
		for _, l := range markdown(b.m.credentials.Sanitize(desc), width, quiet) {
			b.line(0, l...)
		}
	}
	var facts []string
	if id, _ := op["operationId"].(string); id != "" {
		facts = append(facts, "operationId "+id)
	}
	if tags := uniqueStrings(stringList(op["tags"])); len(tags) > 0 {
		facts = append(facts, plural(len(tags), "tag ", "tags ")+strings.Join(tags, ", "))
	}
	if deprecated, _ := op["deprecated"].(bool); deprecated {
		facts = append(facts, "deprecated")
	}
	if len(facts) > 0 {
		b.line(0, sp(strings.Join(facts, "  ·  "), quiet))
	}
	b.notValidated(endpointNotes(spec.Diagnostics, e), width)
	b.servers(e)
	b.security(e)
	b.parameters(e)
	b.requestBody(e)
	b.responses(e)
	b.responseHeaders(e)
	b.links(e)
	b.section("Callbacks")
	callbacks := object(op["callbacks"])
	if len(callbacks) == 0 {
		b.line(0, sp("none", quiet))
	}
	for _, name := range sortedKeys(callbacks) {
		b.pick(0, sp(name, bold), plain("  "), sp("not validated", warnStyle), plain("  "), sp("callbacks are not supported yet", quiet))
	}
	b.diagnostics(spec, e, width)
	b.blank()
	b.line(0, sp("End of contract.", quiet))
}

func (b *contractBuilder) servers(e project.Endpoint) {
	type server struct{ url, desc string }
	var list []server
	raw := e.Operation["servers"]
	if raw == nil {
		raw = e.Context["servers"]
	}
	for _, item := range anyList(raw) {
		s := object(item)
		u, _ := s["url"].(string)
		d, _ := s["description"].(string)
		if u != "" {
			list = append(list, server{u, d})
		}
	}
	if host, _ := e.Context["host"].(string); host != "" && len(list) == 0 {
		schemes := stringList(e.Context["schemes"])
		if len(schemes) == 0 {
			schemes = []string{"https"}
		}
		base, _ := e.Context["basePath"].(string)
		for _, scheme := range schemes {
			list = append(list, server{scheme + "://" + host + base, ""})
		}
	}
	b.section("Servers")
	if len(list) == 0 {
		b.line(0, sp("none: requests go to the environment's base URL", quiet))
		return
	}
	here := ""
	if env, ok := b.m.envByID(b.m.data.activeEnv); ok {
		here, _ = b.m.baseURL(env)
	}
	for _, s := range list {
		spans := []span{plain(s.url)}
		if s.desc != "" {
			spans = append(spans, plain("  "), sp(s.desc, quiet))
		}
		if here != "" && strings.TrimRight(here, "/") == strings.TrimRight(s.url, "/") {
			spans = append(spans, sp("  ← sends here", accent))
		}
		b.pick(0, spans...)
	}
}

func (b *contractBuilder) security(e project.Endpoint) {
	raw, ok := e.Operation["security"]
	if !ok {
		raw = e.Context["security"]
	}
	reqs := anyList(raw)
	schemes := object(e.Context["securitySchemes"])
	if schemes == nil {
		schemes = object(e.Context["securityDefinitions"])
	}
	b.section("Security")
	if len(reqs) == 0 {
		b.line(0, sp("none", quiet))
		return
	}
	if len(reqs) > 1 {
		b.line(0, sp("Any one of these:", quiet))
	}
	for _, item := range reqs {
		req := object(item)
		if len(req) == 0 {
			b.pick(0, sp("none", bold), plain("  "), sp("may also be sent without credentials", quiet))
			continue
		}
		for _, name := range sortedKeys(req) {
			s := object(schemes[name])
			kind, _ := s["type"].(string)
			facts := []string{kind}
			switch kind {
			case "apiKey":
				in, _ := s["in"].(string)
				param, _ := s["name"].(string)
				facts = append(facts, in+" "+param)
			case "http", "basic":
				if scheme, _ := s["scheme"].(string); scheme != "" {
					facts = append(facts, scheme)
				}
			}
			if scopes := stringList(req[name]); len(scopes) > 0 {
				facts = append(facts, "scopes "+strings.Join(scopes, ", "))
			}
			if s == nil {
				facts = []string{"not defined in the contract"}
			}
			b.pick(0, sp(name, bold), plain("  "), sp(strings.Join(facts, " · "), quiet))
		}
	}
}

// contractParams merges path-level and operation inputs, the operation's
// winning, and leaves out the Swagger 2 body.
func contractParams(e project.Endpoint) []map[string]any {
	var out []map[string]any
	seen := map[string]int{}
	for _, raw := range []any{e.PathInputs, e.Operation["parameters"]} {
		for _, item := range anyList(raw) {
			p := object(item)
			if p == nil || p["in"] == "body" {
				continue
			}
			key := fmt.Sprint(p["in"], ":", p["name"])
			if i, ok := seen[key]; ok {
				out[i] = p
				continue
			}
			seen[key] = len(out)
			out = append(out, p)
		}
	}
	return out
}

func (b *contractBuilder) parameters(e project.Endpoint) {
	params := contractParams(e)
	b.section("Parameters")
	if len(params) == 0 {
		b.line(0, sp("none", quiet))
		return
	}
	order := map[string]int{"path": 0, "query": 1, "header": 2, "cookie": 3, "formData": 4}
	sort.SliceStable(params, func(i, j int) bool {
		return order[fmt.Sprint(params[i]["in"])] < order[fmt.Sprint(params[j]["in"])]
	})
	nameWidth := 0
	for _, p := range params {
		nameWidth = max(nameWidth, len(fmt.Sprint(p["name"])))
	}
	nameWidth = min(nameWidth, 24)
	for _, p := range params {
		in, _ := p["in"].(string)
		name, _ := p["name"].(string)
		schema := object(p["schema"])
		if schema == nil {
			schema = p // Swagger 2 keeps the type on the parameter.
		}
		required, _ := p["required"].(bool)
		facts := b.facts(schema, &required, false)
		if style, _ := p["style"].(string); style != "" {
			text := "style " + style
			if explode, ok := p["explode"].(bool); ok && explode {
				text += ", explode"
			}
			facts = append(facts, text)
		}
		if ex := exampleText(p["example"]); ex != "" && schema["example"] == nil {
			facts = append(facts, "example "+ex)
		}
		key := "param:" + in + ":" + name
		r := cRow{spans: []span{sp(pad(in, 7), quiet), sp(pad(name, nameWidth), bold), plain("  "), sp(strings.Join(facts, " · "), quiet)}, pick: true}
		r.ref = b.name(schema)
		if expandable(schema) {
			r.key, r.open = key, b.isOpen(key, false)
		}
		b.rows = append(b.rows, r)
		if r.open {
			b.children(1, schema, key)
		}
	}
}

func (b *contractBuilder) requestBody(e project.Endpoint) {
	b.section("Request body")
	type media struct {
		name   string
		schema map[string]any
	}
	var list []media
	required := false
	if rb := object(e.Operation["requestBody"]); rb != nil {
		required, _ = rb["required"].(bool)
		content := object(rb["content"])
		for _, name := range sortedKeys(content) {
			list = append(list, media{name, object(object(content[name])["schema"])})
		}
	}
	for _, item := range anyList(e.Operation["parameters"]) {
		if p := object(item); p != nil && p["in"] == "body" {
			required, _ = p["required"].(bool)
			types := stringList(e.Operation["consumes"])
			if len(types) == 0 {
				types = stringList(e.Context["consumes"])
			}
			if len(types) == 0 {
				types = []string{"application/json"}
			}
			list = append(list, media{strings.Join(types, ", "), object(p["schema"])})
		}
	}
	if len(list) == 0 {
		b.line(0, sp("none", quiet))
		return
	}
	for _, mt := range list {
		facts := mt.name
		if required {
			facts += " · required"
		}
		b.line(0, sp("content", quiet), plain(" "), plain(facts))
		if mt.schema != nil {
			b.node(0, "", nil, mt.schema, "body:"+mt.name, true)
		}
	}
}

func (b *contractBuilder) responses(e project.Endpoint) {
	responses := object(e.Operation["responses"])
	b.section("Responses")
	codes := sortedKeys(responses)
	if len(codes) == 0 {
		b.line(0, sp("none", quiet))
		return
	}
	for _, code := range codes {
		r := object(responses[code])
		desc, _ := r["description"].(string)
		var mediaNames []string
		schema := object(r["schema"])
		content := object(r["content"])
		for _, name := range sortedKeys(content) {
			mediaNames = append(mediaNames, name)
		}
		if len(mediaNames) > 0 {
			pickName := mediaNames[0]
			if _, ok := content["application/json"]; ok {
				pickName = "application/json"
			}
			schema = object(object(content[pickName])["schema"])
		}
		n, _ := strconv.Atoi(code)
		style := statusStyle(n)
		if n == 0 {
			style = quiet
		}
		spans := []span{sp(pad(code, 8), style)}
		var facts []string
		if desc != "" {
			facts = append(facts, desc)
		}
		facts = append(facts, mediaNames...)
		ref := b.name(schema)
		switch {
		case ref != "":
			facts = append(facts, ref+" →")
		case schema != nil:
			facts = append(facts, typeLabel(schema, b.name))
		default:
			facts = append(facts, "no body")
		}
		spans = append(spans, plain(strings.Join(facts, " · ")))
		key := "res:" + code
		row := cRow{spans: spans, pick: true, ref: ref}
		if schema != nil {
			row.key, row.open = key, b.isOpen(key, false)
		}
		b.rows = append(b.rows, row)
		if !row.open {
			continue
		}
		if expandable(schema) {
			b.children(1, schema, key)
		} else {
			b.node(1, "", nil, schema, key+"/body", false)
		}
	}
}

// responseHeaders lists the headers each response declares, under its code.
func (b *contractBuilder) responseHeaders(e project.Endpoint) {
	responses := object(e.Operation["responses"])
	any := false
	for _, code := range sortedKeys(responses) {
		headers := object(object(responses[code])["headers"])
		if len(headers) == 0 {
			continue
		}
		any = true
		b.blank()
		b.line(0, sp("Response headers", accentBold), sp("  "+code, quiet))
		width := 0
		for name := range headers {
			width = max(width, len(name))
		}
		for _, name := range sortedKeys(headers) {
			h := object(headers[name])
			hs := object(h["schema"])
			if hs == nil {
				hs = h // Swagger 2 keeps the type on the header.
			}
			required, _ := h["required"].(bool)
			facts := b.facts(hs, &required, false)
			if desc, _ := h["description"].(string); desc != "" {
				facts = append(facts, desc)
			}
			b.pick(0, sp(pad(name, min(width, 28)), bold), plain("  "), sp(strings.Join(facts, " · "), quiet))
		}
	}
	if !any {
		b.section("Response headers")
		b.line(0, sp("none", quiet))
	}
}

// links lists the follow-up operations responses point to. Reqscope shows
// them but does not follow or check them.
func (b *contractBuilder) links(e project.Endpoint) {
	b.section("Links")
	responses := object(e.Operation["responses"])
	found := false
	for _, code := range sortedKeys(responses) {
		links := object(object(responses[code])["links"])
		for _, name := range sortedKeys(links) {
			found = true
			l := object(links[name])
			target, _ := l["operationId"].(string)
			if target != "" {
				target = "operationId " + target
			} else if ref, _ := l["operationRef"].(string); ref != "" {
				target = "operationRef " + ref
			}
			b.pick(0, sp(code+" › "+name, bold), plain("  "), sp(target, quiet))
			b.line(1, sp("not validated", warnStyle), plain("  "), sp("links are not supported yet", quiet))
		}
	}
	if !found {
		b.line(0, sp("none", quiet))
	}
}

// diagnostics lists, in the API's own terms, every importer note about the
// operation: what is not validated and where, and anything else it said.
func (b *contractBuilder) diagnostics(spec *project.Specification, e project.Endpoint, width int) {
	b.section("Diagnostics")
	notes := endpointNotes(spec.Diagnostics, e)
	if len(notes) == 0 {
		b.line(0, sp("none", quiet))
		return
	}
	prefix := "/paths/" + e.Path + "/" + strings.ToLower(e.Method) + "/"
	for _, d := range notes {
		pointer, ok := strings.CutPrefix(d, unsupportedNote)
		if !ok {
			b.text("▲ "+d, warnStyle, width)
			continue
		}
		rest := pointer[strings.Index(pointer, prefix)+len(prefix):]
		i := strings.LastIndex(rest, "/")
		kw := rest[i+1:]
		place := operationPlace(e, rest[:max(0, i)])
		if place == "" {
			place = "operation"
		}
		b.pick(0, sp("▲ "+place, warnStyle), plain("  "), sp("not validated: \""+kw+"\" is unsupported", quiet))
	}
}

// operationPlace turns a pointer inside an operation into the words the
// viewer uses: a response code or the request body, then field names.
func operationPlace(e project.Endpoint, pointer string) string {
	// Media types hold a slash, so the schema is found by name, not by part.
	var head []string
	tail := pointer
	switch {
	case strings.HasPrefix(pointer, "responses/"):
		code, after, _ := strings.Cut(strings.TrimPrefix(pointer, "responses/"), "/")
		head, tail = []string{code}, after
	case strings.HasPrefix(pointer, "requestBody"):
		head, tail = []string{"request body"}, strings.TrimPrefix(pointer, "requestBody")
	case strings.HasPrefix(pointer, "parameters/"):
		index, after, _ := strings.Cut(strings.TrimPrefix(pointer, "parameters/"), "/")
		name := "parameter " + index
		if n, err := strconv.Atoi(index); err == nil {
			if p := object(listAt(e.Operation["parameters"], n)); p != nil {
				name = fmt.Sprint("parameter ", p["name"])
			}
		}
		head, tail = []string{name}, after
	}
	if i := strings.Index(tail, "/schema"); i >= 0 && strings.Contains(tail[:i]+"/", "content/") {
		tail = tail[i:]
	}
	parts := head
	for _, part := range strings.Split(tail, "/") {
		switch part {
		case "", "schema", "properties", "content":
		case "items":
			parts = append(parts, "[]")
		default:
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, " › ")
}

func listAt(v any, i int) any {
	l := anyList(v)
	if i < 0 || i >= len(l) {
		return nil
	}
	return l[i]
}

// schemaPage lays out one named schema: its fields, where operations use
// it and an example.
func (b *contractBuilder) schemaPage(spec *project.Specification, width int) {
	name := b.page.schema
	var def any
	found := false
	for _, s := range spec.Schemas {
		if s.Name == name {
			def, found = s.Definition, true
			break
		}
	}
	if !found {
		b.line(0, sp("This schema is no longer in the contract.", quiet))
		return
	}
	schema := object(def)
	b.line(0, sp(name, bold))
	pointer := "#/components/schemas/" + name
	if spec.Version == "2.0" {
		pointer = "#/definitions/" + name
	}
	desc, _ := schema["description"].(string)
	if desc = strings.TrimSpace(desc); desc != "" {
		b.text(desc+"  "+pointer, quiet, width)
	} else {
		b.line(0, sp(pointer, quiet))
	}
	b.notValidated(relevantNotes(spec.Diagnostics, "/schemas/"+name+"/", "/definitions/"+name+"/"), width)
	b.section("Fields")
	switch {
	case schema == nil:
		b.line(0, sp(fmt.Sprintf("%v: any value", def), quiet))
	case hasFields(schema):
		b.children(0, schema, "schema")
	default:
		b.node(0, "", nil, schema, "schema", true)
	}
	b.section("Used by")
	uses := b.m.schemaUses(spec)[name]
	if len(uses) == 0 {
		b.line(0, sp("No operation uses it.", quiet))
	}
	for _, u := range uses {
		b.line(0, sp(u.method, methodStyle(u.method)), plain(" "+u.path), sp(" · "+u.place, quiet))
	}
	if sample := schemaExample(schema); sample != nil {
		b.section("Example")
		for _, line := range b.m.sampleLines(sample) {
			b.line(0, sp(line, quiet))
		}
	}
	b.blank()
	b.line(0, sp("End of schema.", quiet))
}

func schemaExample(s map[string]any) any {
	if s == nil {
		return nil
	}
	if ex, ok := s["example"]; ok {
		return ex
	}
	return project.SchemaSample(s)
}

// node is one schema as a row: a field when name is set, then its
// children when it is expanded.
func (b *contractBuilder) node(depth int, name string, required *bool, s map[string]any, key string, start bool) {
	b.field(depth, name, 0, required, s, key, start)
}

// field is node with its name padded to width, so a schema's fields line up.
func (b *contractBuilder) field(depth int, name string, width int, required *bool, s map[string]any, key string, start bool) {
	facts := b.facts(s, required, true)
	var spans []span
	if name != "" {
		if expandable(s) {
			width -= 2 // the ▸ marker takes two columns
		}
		spans = append(spans, sp(pad(name, max(width, len(name))), bold), plain("  "))
	}
	spans = append(spans, sp(strings.Join(facts, " · "), quiet))
	r := cRow{depth: depth, spans: spans, pick: true, ref: b.refOf(s)}
	if expandable(s) {
		// What is not validated starts open, so its reason is read.
		r.key, r.open = key, b.isOpen(key, start || hasUnsupported(s))
		if !r.open && containsUnsupported(s) {
			r.spans = append(r.spans, sp(" · ▲ not validated", warnStyle))
		}
	}
	b.rows = append(b.rows, r)
	if ex, ok := s["example"]; ok && ex != nil && len(exampleText(ex)) > 40 {
		b.line(depth+1, sp("example "+clip(exampleText(ex), 200), quiet))
	}
	if r.open {
		b.children(depth+1, s, key)
	}
}

// refOf is the named schema a row opens: the schema itself, or what its
// array holds.
func (b *contractBuilder) refOf(s map[string]any) string {
	if name := b.name(s); name != "" {
		return name
	}
	if items := object(s["items"]); items != nil {
		return b.name(items)
	}
	return ""
}

// children lists what a schema holds: its fields (or its array items'),
// the branches of a oneOf, anyOf or allOf, and what is not validated.
func (b *contractBuilder) children(depth int, s map[string]any, key string) {
	if depth > 24 {
		return
	}
	for _, kw := range sortedKeys(s) {
		if project.UnsupportedKeywords[kw] {
			b.pick(depth, sp("not validated", warnStyle), plain("  "), sp(unsupportedReason(kw, s), quiet))
		}
	}
	target := s
	if items := object(s["items"]); items != nil && object(s["properties"]) == nil {
		target = items
		for _, kw := range sortedKeys(items) {
			if project.UnsupportedKeywords[kw] {
				b.pick(depth, sp("not validated", warnStyle), plain("  "), sp(unsupportedReason(kw, items), quiet))
			}
		}
	}
	for _, kw := range []string{"oneOf", "anyOf", "allOf"} {
		for i, branch := range anyList(target[kw]) {
			bs := object(branch)
			if bs == nil {
				continue
			}
			label := b.name(bs)
			if label != "" {
				label += " →"
			} else {
				label = "option " + strconv.Itoa(i+1)
			}
			b.node(depth, label, nil, bs, fmt.Sprintf("%s/%s/%d", key, kw, i), false)
		}
	}
	props := object(target["properties"])
	need := map[string]bool{}
	for _, n := range stringList(target["required"]) {
		need[n] = true
	}
	width := 0
	for name, ps := range props {
		w := len(name)
		if expandable(object(ps)) {
			w += 2
		}
		width = max(width, w)
	}
	width = min(width, 24)
	// Decoding loses the contract's field order, so names sort.
	for _, name := range sortedKeys(props) {
		ps := object(props[name])
		if ps == nil {
			continue
		}
		req := need[name]
		b.field(depth, name, width, &req, ps, key+"/"+name, false)
	}
}

// unsupportedReason says why a keyword is not validated.
func unsupportedReason(kw string, s map[string]any) string {
	switch kw {
	case "not":
		return "\"not\" schemas are not supported yet"
	case "patternProperties":
		return "patternProperties \"" + strings.Join(sortedKeys(object(s[kw])), "\", \"") + "\" is not supported yet"
	case "oneOf":
		if s["discriminator"] == nil {
			return "oneOf without a discriminator can't be told apart"
		}
	}
	return kw + " is not supported yet"
}

// facts describe a schema in a few words: its type, whether it is required
// and the constraints a value must meet.
func (b *contractBuilder) facts(s map[string]any, required *bool, field bool) []string {
	facts := []string{typeLabel(s, b.name)}
	if required != nil {
		facts = append(facts, map[bool]string{true: "required", false: "optional"}[*required])
	}
	if f, _ := s["format"].(string); f != "" {
		facts = append(facts, f)
	}
	num := func(k string) (string, bool) {
		v, ok := s[k]
		if !ok {
			return "", false
		}
		if _, isBool := v.(bool); isBool {
			return "", false
		}
		return exampleText(v), true
	}
	if v, ok := num("minimum"); ok {
		facts = append(facts, "min "+v)
	}
	if v, ok := num("exclusiveMinimum"); ok {
		facts = append(facts, "> "+v)
	}
	if v, ok := num("maximum"); ok {
		facts = append(facts, "max "+v)
	}
	if v, ok := num("exclusiveMaximum"); ok {
		facts = append(facts, "< "+v)
	}
	if v, ok := num("multipleOf"); ok {
		facts = append(facts, "multiple of "+v)
	}
	if v, ok := num("minLength"); ok {
		facts = append(facts, "min "+v+plural(atoi(v), " char", " chars"))
	}
	if v, ok := num("maxLength"); ok {
		facts = append(facts, "max "+v+plural(atoi(v), " char", " chars"))
	}
	if v, ok := num("minItems"); ok {
		facts = append(facts, "min "+v+plural(atoi(v), " item", " items"))
	}
	if v, ok := num("maxItems"); ok {
		facts = append(facts, "max "+v+plural(atoi(v), " item", " items"))
	}
	if unique, _ := s["uniqueItems"].(bool); unique {
		facts = append(facts, "unique items")
	}
	if p, _ := s["pattern"].(string); p != "" {
		facts = append(facts, "pattern "+p)
	}
	for _, flag := range [][2]string{{"readOnly", "read-only"}, {"writeOnly", "write-only"}, {"nullable", "nullable"}, {"deprecated", "deprecated"}} {
		if on, _ := s[flag[0]].(bool); on {
			facts = append(facts, flag[1])
		}
	}
	if values := anyList(s["enum"]); len(values) > 0 {
		parts := make([]string, len(values))
		for i, v := range values {
			parts[i] = exampleText(v)
		}
		facts = append(facts, "enum "+strings.Join(parts, " | "))
	}
	if v, ok := s["const"]; ok {
		facts = append(facts, "const "+exampleText(v))
	}
	if v, ok := s["default"]; ok && v != nil {
		facts = append(facts, "default "+exampleText(v))
	}
	if ex, ok := s["example"]; ok && ex != nil && field {
		if text := exampleJSON(ex); len(text) <= 40 {
			facts = append(facts, "example "+text)
		}
	} else if ok && ex != nil && len(exampleText(ex)) <= 40 {
		facts = append(facts, "example "+exampleText(ex))
	}
	return facts
}

func exampleJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

// typeLabel is a schema's type as the contract reads: a named schema with
// →, an array of something, or the branches of a oneOf.
func typeLabel(s map[string]any, name func(map[string]any) string) string {
	if n := name(s); n != "" {
		return n + " →"
	}
	for _, kw := range []string{"oneOf", "anyOf", "allOf"} {
		branches := anyList(s[kw])
		if len(branches) == 0 {
			continue
		}
		parts := make([]string, len(branches))
		for i, br := range branches {
			if n := name(object(br)); n != "" {
				parts[i] = n
			} else {
				parts[i] = "option " + strconv.Itoa(i+1)
			}
		}
		return kw + " " + strings.Join(parts, " | ")
	}
	kind, _ := s["type"].(string)
	if list := stringList(s["type"]); kind == "" && len(list) > 0 {
		kind = strings.Join(list, " | ")
	}
	if kind == "array" || kind == "" && s["items"] != nil {
		items := object(s["items"])
		if n := name(items); n != "" {
			return n + "[] →"
		}
		if items == nil {
			return "array"
		}
		return strings.TrimSuffix(typeLabel(items, name), " →") + "[]"
	}
	if kind == "" && s["properties"] != nil {
		kind = "object"
	}
	if kind == "object" {
		if n := len(object(s["properties"])); n > 0 {
			return fmt.Sprintf("object · %d field%s", n, plural(n, "", "s"))
		}
	}
	if kind == "" {
		return "any"
	}
	return kind
}

// hasFields is true for an object, or an array of objects, whose fields can
// be listed straight under its row.
func hasFields(s map[string]any) bool {
	if len(object(s["properties"])) > 0 {
		return true
	}
	items := object(s["items"])
	return items != nil && len(object(items["properties"])) > 0
}

func expandable(s map[string]any) bool {
	if s == nil {
		return false
	}
	if hasFields(s) {
		return true
	}
	for _, t := range []map[string]any{s, object(s["items"])} {
		for kw := range t {
			if project.UnsupportedKeywords[kw] {
				return true
			}
		}
	}
	return false
}

func hasUnsupported(s map[string]any) bool {
	for kw := range s {
		if project.UnsupportedKeywords[kw] {
			return true
		}
	}
	return false
}

// containsUnsupported is whether a schema uses, anywhere inside it, a
// keyword Reqscope does not validate. Field names are not keywords, so
// properties are looked into by value only.
func containsUnsupported(v any) bool {
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			if project.UnsupportedKeywords[k] {
				return true
			}
			if k == "properties" {
				for _, p := range object(x) {
					if containsUnsupported(p) {
						return true
					}
				}
				continue
			}
			if containsUnsupported(x) {
				return true
			}
		}
	case []any:
		for _, x := range v {
			if containsUnsupported(x) {
				return true
			}
		}
	}
	return false
}

func object(v any) map[string]any { m, _ := v.(map[string]any); return m }
func anyList(v any) []any         { l, _ := v.([]any); return l }

// uniqueStrings drops repeats, keeping the first of each.
func uniqueStrings(list []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range list {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func stringList(v any) []string {
	var out []string
	for _, x := range anyList(v) {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// schemaIndex recognises named schemas inside a contract. References are
// resolved on import, so a named schema shows up as a copy of its
// definition; a fingerprint of the definition finds it again.
type schemaIndex struct {
	byPrint map[string]string
	uses    map[string][]schemaUse
}

// schemaUse is one place an operation uses a named schema.
type schemaUse struct {
	endpointID, method, path, place string
}

func fingerprint(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

// name is the named schema s is a copy of, or "". A definition that says
// no more than a type and format is not recognised: it would match every
// value of that type.
func (x *schemaIndex) name(s map[string]any) string {
	if x == nil || len(s) == 0 {
		return ""
	}
	return x.byPrint[fingerprint(s)]
}

func (m *Model) schemaIndex(spec *project.Specification) *schemaIndex {
	if m.schemaIdxGen != m.data.specGen || m.schemaIdx == nil {
		m.schemaIdx, m.schemaIdxGen = map[string]*schemaIndex{}, m.data.specGen
	}
	if x := m.schemaIdx[spec.ID]; x != nil {
		return x
	}
	x := &schemaIndex{byPrint: map[string]string{}}
	for _, s := range spec.Schemas {
		def := object(s.Definition)
		distinct := false
		for k := range def {
			switch k {
			case "type", "format", "nullable", "readOnly", "writeOnly":
			default:
				distinct = true
			}
		}
		if !distinct {
			continue
		}
		if p := fingerprint(def); p != "" {
			if _, taken := x.byPrint[p]; !taken {
				x.byPrint[p] = s.Name
			}
		}
	}
	m.schemaIdx[spec.ID] = x
	return x
}

// schemaUses finds where each named schema is used, once per contract
// change.
func (m *Model) schemaUses(spec *project.Specification) map[string][]schemaUse {
	x := m.schemaIndex(spec)
	if x.uses != nil {
		return x.uses
	}
	x.uses = map[string][]schemaUse{}
	seen := map[string]bool{}
	for _, e := range spec.Endpoints {
		var walk func(s map[string]any, place []string, depth int)
		walk = func(s map[string]any, place []string, depth int) {
			if s == nil || depth > 16 {
				return
			}
			if name := x.name(s); name != "" {
				where := strings.Join(place, " › ")
				if k := e.ID + "|" + name + "|" + where; !seen[k] {
					seen[k] = true
					x.uses[name] = append(x.uses[name], schemaUse{e.ID, e.Method, e.Path, where})
				}
			}
			props := object(s["properties"])
			for _, n := range sortedKeys(props) {
				walk(object(props[n]), append(append([]string(nil), place...), n), depth+1)
			}
			if items := object(s["items"]); items != nil {
				// A named item is used by the array field itself.
				next := place
				if x.name(items) == "" {
					next = append(append([]string(nil), place...), "[]")
				}
				walk(items, next, depth+1)
			}
			for _, kw := range []string{"oneOf", "anyOf", "allOf"} {
				for _, br := range anyList(s[kw]) {
					walk(object(br), place, depth+1)
				}
			}
		}
		for _, p := range contractParams(e) {
			walk(object(p["schema"]), []string{"parameter " + fmt.Sprint(p["name"])}, 0)
		}
		if rb := object(e.Operation["requestBody"]); rb != nil {
			content := object(rb["content"])
			for _, name := range sortedKeys(content) {
				walk(object(object(content[name])["schema"]), []string{"request body"}, 0)
			}
		}
		for _, item := range anyList(e.Operation["parameters"]) {
			if p := object(item); p != nil && p["in"] == "body" {
				walk(object(p["schema"]), []string{"request body"}, 0)
			}
		}
		responses := object(e.Operation["responses"])
		for _, code := range sortedKeys(responses) {
			r := object(responses[code])
			walk(object(r["schema"]), []string{"response " + code}, 0)
			content := object(r["content"])
			for _, name := range sortedKeys(content) {
				walk(object(object(content[name])["schema"]), []string{"response " + code}, 0)
			}
		}
	}
	return x.uses
}

// usedByCount is how many operations use a named schema.
func usedByCount(uses []schemaUse) int {
	ids := map[string]bool{}
	for _, u := range uses {
		ids[u.endpointID] = true
	}
	return len(ids)
}
