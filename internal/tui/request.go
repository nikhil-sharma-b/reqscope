package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

// draft is one request being edited, with the last response it produced.
// Drafts live for the session, one per endpoint or saved request, so moving
// between endpoints never throws away what was typed.
type draft struct {
	key         string
	request     project.RequestDraft
	guided      []project.GuidedField
	caseRes     *project.CaseResource
	caseEdits   *project.Case
	baseline    string
	label       string
	fromHistory string

	cursor  int
	offset  int
	editing *textInput
	editKey string

	exchange *project.Exchange
	view     responseBody
	// sendErr is why the last send got no response, when no cause was named.
	sendErr string
	scroll  int
	find    *textInput
	finding bool
	headers bool

	// conflict is the version on disk when it changed under unsaved edits.
	conflict *project.CaseResource
	deleted  bool
	// stash keeps the raw body while the body type is a form, and
	// stashForm the form fields while it is not, so cycling types loses nothing.
	stash     string
	stashForm []project.FormField

	// contractType is the media type the contract gives the body.
	contractType string
	// bodyDiff is the last change made to the body in the editor, shown
	// under the body row until the request is sent.
	bodyDiff []diffLine
	// sending is set while this draft's request is in flight, from
	// sendStart; cancelled is how long it ran when cancelled.
	sending   bool
	sendStart time.Time
	cancelled time.Duration
	// naming is the name typed in the request line's state slot before
	// the request is saved; nameErr is why that name cannot be used.
	naming  *textInput
	nameErr string
	// nameClash is set when another saved request under the endpoint
	// already has the name.
	nameClash bool
}

func encodeDraft(d project.RequestDraft) string {
	b, _ := json.Marshal(d)
	return string(b)
}

func newDraft(key string, r project.RequestDraft) *draft {
	if r.Path == nil {
		r.Path = map[string]string{}
	}
	return &draft{key: key, request: r, baseline: encodeDraft(r)}
}

func (d *draft) title() string {
	if d.caseRes != nil {
		return d.workingCase().Name
	}
	return d.label
}

// dirty is true for saved requests with edits not yet written. Scratch and
// endpoint drafts are kept for the session and never block leaving.
func (d *draft) dirty() bool {
	return d.caseRes != nil && (encodeDraft(d.request) != d.baseline || len(d.caseChanges()) > 0)
}

func (d *draft) workingCase() project.Case {
	c := d.caseRes.Case
	if d.caseEdits != nil {
		c = *d.caseEdits
	}
	c.Request = d.request
	return c
}

func (d *draft) caseChanges() []string {
	var changes []string
	if d.caseEdits == nil {
		return changes
	}
	diff := compareCaseDetails(d.caseRes.Case, *d.caseEdits)
	if diff.name {
		changes = append(changes, "the name")
	}
	if diff.checks {
		changes = append(changes, "the checks")
	}
	if diff.rules {
		changes = append(changes, "the comparison rules")
	}
	return changes
}

type caseDetailChanges struct{ name, checks, rules bool }

func compareCaseDetails(before, after project.Case) caseDetailChanges {
	return caseDetailChanges{
		name:   before.Name != after.Name,
		checks: !reflect.DeepEqual(before.Validation, after.Validation),
		rules:  !reflect.DeepEqual(before.ComparisonIgnore, after.ComparisonIgnore),
	}
}

func (d *draft) setExchange(ex project.Exchange) {
	d.exchange = &ex
	d.view = describeBody(ex)
	d.scroll = 0
}

type rowKind int

const (
	rowURL rowKind = iota
	rowModule
	rowValue
	rowGhost
	rowAdd
	rowBody
	// rowOptional is a contract input the request does not send yet;
	// rowDefault one whose contract default applies until it is edited.
	rowOptional
	rowDefault
)

type formRow struct {
	key, section, label, value, ghost, note string
	kind                                    rowKind
	required                                bool
	// guide is the contract's description of the input, when it has one.
	guide *project.GuidedField
}

var templateParam = regexp.MustCompile(`\{\{[^{}]*\}\}|\{([^{}]+)\}`)

// pathParams lists {name} placeholders, skipping {{variables}}.
func pathParams(path string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range templateParam.FindAllStringSubmatch(path, -1) {
		if m[1] != "" && !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	return out
}

func (d *draft) guidedFor(in string) []project.GuidedField {
	var out []project.GuidedField
	for _, g := range d.guided {
		if g.In == in {
			out = append(out, g)
		}
	}
	return out
}

func (d *draft) suggestion(in, name string) (project.GuidedField, bool) {
	for _, g := range d.guided {
		if g.In == in && g.Name == name {
			return g, true
		}
	}
	return project.GuidedField{}, false
}

func ghostText(g project.GuidedField) string {
	if ex := exampleText(g.Suggestion); ex != "" {
		return "e.g. " + ex
	}
	if g.Description != "" {
		return g.Description
	}
	if g.Required {
		return ""
	}
	return "optional"
}

func bodyLabel(kind string) string {
	switch kind {
	case "json":
		return "JSON"
	case "form":
		return "form"
	case "multipart":
		return "multipart form"
	}
	return "raw"
}

func (m *Model) currentRow() (formRow, bool) {
	if m.req == nil {
		return formRow{}, false
	}
	rows := m.rows(m.req)
	if len(rows) == 0 {
		return formRow{}, false
	}
	m.req.cursor = max(0, min(m.req.cursor, len(rows)-1))
	return rows[m.req.cursor], true
}

func (d *draft) moveCursor(id action, page int) {
	switch id {
	case actUp:
		d.cursor--
	case actDown:
		d.cursor++
	case actTop:
		d.cursor = 0
	case actBottom:
		d.cursor = 1 << 20
	case actPageDown:
		d.cursor += page
	case actPageUp:
		d.cursor -= page
	}
	d.cursor = max(0, d.cursor)
}

func (d *draft) scrollResponse(id action, page int) {
	switch id {
	case actUp:
		d.scroll--
	case actDown:
		d.scroll++
	case actTop:
		d.scroll = 0
	case actBottom:
		d.scroll = 1 << 20
	case actPageDown:
		d.scroll += page
	case actPageUp:
		d.scroll -= page
	}
	d.scroll = max(0, d.scroll)
}

// displayPath shortens a file path for display: relative inside the
// project, from ~ inside the home folder. The filename is what matters.
func (m *Model) displayPath(path string) string {
	if root, err := filepath.Abs(m.root); err == nil {
		if rel, err := filepath.Rel(root, path); err == nil && !strings.HasPrefix(rel, "..") {
			return rel
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		if rel, err := filepath.Rel(home, path); err == nil && !strings.HasPrefix(rel, "..") {
			return "~/" + rel
		}
	}
	return path
}

// bodyPreview pretty-prints a JSON body for display; the draft keeps the
// exact text the person wrote.
func bodyPreview(r project.RequestDraft, width int) []string {
	if r.BodyFile != "" || r.Body == "" {
		return nil
	}
	text := r.Body
	var out bytes.Buffer
	if json.Indent(&out, []byte(text), "", "  ") == nil {
		text = out.String()
	}
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		lines = append(lines, clip(jsonLine(line), width))
	}
	return lines
}

var jsonKey = regexp.MustCompile(`^(\s*)("(?:[^"\\]|\\.)*")(:)(.*)$`)

// jsonLine colours object keys; values keep the default colour.
func jsonLine(line string) string {
	if m := jsonKey.FindStringSubmatch(line); m != nil {
		return m[1] + accent.Render(m[2]) + quiet.Render(m[3]) + m[4]
	}
	return line
}

func statusText(code int) string {
	if text := http.StatusText(code); text != "" {
		return strconv.Itoa(code) + " " + text
	}
	return strconv.Itoa(code)
}

func bodyLines(ex project.Exchange) []string {
	if ex.Body == "" {
		return nil
	}
	text := ex.Body
	var out bytes.Buffer
	if json.Indent(&out, []byte(text), "", "  ") == nil {
		text = out.String()
	}
	return strings.Split(strings.TrimRight(text, "\n"), "\n")
}

// inputKey feeds keys to whichever text field is open on the screen.
func (m *Model) inputKey(msg tea.KeyPressMsg) (bool, tea.Cmd) {
	key := msg.String()
	if m.screen == browseScreen {
		l := &m.lists[m.place]
		if !l.filtering {
			return false, nil
		}
		switch key {
		case "enter":
			l.filtering = false
			if l.query() == "" {
				m.clearFind()
			}
		case "esc":
			m.clearFind()
		case "up", "ctrl+p":
			m.navigate(actUp)
		case "down", "ctrl+n":
			m.navigate(actDown)
		default:
			if l.filter.update(msg) {
				m.inputChanged()
			}
		}
		return true, nil
	}
	d := m.req
	if d == nil {
		return false, nil
	}
	if d.naming != nil {
		m.namingKey(d, msg)
		return true, nil
	}
	if d.editing != nil {
		switch key {
		case "enter":
			value := d.editing.String()
			d.editing = nil
			m.commitEdit(d, d.editKey, value)
		case "esc":
			d.editing = nil
		default:
			d.editing.update(msg)
		}
		return true, nil
	}
	if d.finding {
		switch key {
		case "enter":
			d.finding = false
			if d.find.String() == "" {
				d.find = nil
			}
		case "esc":
			d.find, d.finding = nil, false
		default:
			if d.find.update(msg) {
				d.scroll = 0
			}
		}
		return true, nil
	}
	if key == "esc" && d.find != nil {
		d.find = nil
		return true, nil
	}
	return false, nil
}

func (m *Model) activeInput() *textInput {
	if m.screen == browseScreen {
		if l := &m.lists[m.place]; l.filtering {
			return l.filter
		}
		return nil
	}
	if d := m.req; d != nil {
		if d.naming != nil {
			return d.naming
		}
		if d.editing != nil {
			return d.editing
		}
		if d.finding {
			return d.find
		}
	}
	return nil
}

func (m *Model) inputChanged() {
	if m.screen == browseScreen {
		l := &m.lists[m.place]
		l.cursor, l.offset = 0, 0
		m.skipHeader(1)
	} else if m.req != nil && m.req.finding {
		m.req.scroll = 0
	}
}

func (m *Model) requestAction(id action) (bool, tea.Cmd) {
	if m.req == nil {
		switch id {
		case actSend, actSave, actEditRaw, actEdit, actAdd, actRemove, actMethodCycle,
			actBody, actBodyType, actAttach, actFind, actCopy, actCopyURL, actCopyPath, actHeaders, actClearRequest, actSaveAsNew, actReloadCase:
			m.say("Open an endpoint or saved request first")
			return true, nil
		}
		return false, nil
	}
	d := m.req
	switch id {
	case actSend:
		return true, m.send()
	case actSave:
		return true, m.save(d, false)
	case actSaveAsNew:
		return true, m.save(d, true)
	case actEditRaw:
		return true, m.editRaw(d)
	case actEdit:
		return true, m.editRow(d)
	case actAdd:
		row, _ := m.currentRow()
		prefix := map[string]string{"Query": "query", "Headers": "header", "Body": "form", "Variables": "var"}[row.section]
		if prefix == "" || prefix == "form" && d.request.BodyType != "form" && d.request.BodyType != "multipart" {
			prefix = "query"
		}
		placeholder := "name=value"
		if prefix == "header" {
			placeholder = "Name: value"
		}
		d.editing, d.editKey = newInput("", placeholder), "add:"+prefix
		m.selectRow(d, d.editKey)
	case actRemove:
		m.removeRow(d)
	case actMethodCycle:
		if d.request.EndpointID != "" {
			m.say("This request follows the contract, so its method is fixed. Start a blank request with " + m.keyName(actNewRequest) + " on Endpoints to choose one.")
			return true, nil
		}
		methods := []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"}
		next := 0
		for i, method := range methods {
			if strings.EqualFold(method, d.request.Method) {
				next = (i + 1) % len(methods)
			}
		}
		d.request.Method = methods[next]
	case actBody:
		return true, m.editBody(d)
	case actBodyType:
		m.cycleBodyType(d)
	case actAttach:
		m.attachFile(d, "")
	case actFind:
		if d.exchange == nil {
			m.say("Nothing to search yet. Send the request, then search its response.")
			return true, nil
		}
		if d.find == nil {
			d.find = newInput("", "find in the body")
		}
		d.finding = true
	case actCopy:
		switch {
		case d.exchange == nil:
			m.say("Nothing to copy yet. Send the request, then copy its body.")
		case d.exchange.Binary || d.exchange.BodyWithheld:
			m.say("A binary body cannot be copied as text. Copy its URL with " + m.keyName(actCopyURL) + " and fetch it outside Reqscope.")
		default:
			m.ok("Copied the response body")
			return true, tea.SetClipboard(d.exchange.Body)
		}
	case actCopyURL, actCopyPath:
		return true, m.copyTarget(d, id == actCopyPath)
	case actHeaders:
		d.headers = !d.headers
	case actClearRequest:
		fresh := project.RequestDraft{Method: "GET", BodyType: "raw", Module: d.request.Module, Path: map[string]string{}}
		if d.request.EndpointID != "" {
			if e, ok := m.data.endpoints[d.request.EndpointID]; ok {
				fresh, _ = project.EndpointDraft(*e)
			}
		}
		d.request = fresh
		m.say("Request cleared")
	case actReloadCase:
		if d.caseRes == nil {
			m.say("Only a saved request can be reloaded. Save this one first with " + m.keyName(actSave) + ".")
			return true, nil
		}
		current, err := project.GetCase(m.root, d.caseRes.ID)
		if err != nil {
			m.fail(err)
			return true, nil
		}
		m.loadCase(d, current)
		m.ok("Reloaded “" + current.Name + "” from disk")
	default:
		return false, nil
	}
	return true, nil
}

// editRow starts editing the selected field, or does what the row is for.
func (m *Model) editRow(d *draft) tea.Cmd {
	row, ok := m.currentRow()
	if !ok {
		return nil
	}
	switch row.kind {
	case rowModule:
		options := append([]string{""}, m.moduleChoices()...)
		for i, id := range options {
			if id == d.request.Module {
				d.request.Module = options[(i+1)%len(options)]
				break
			}
		}
		return nil
	case rowBody:
		if d.request.BodyType == "form" || d.request.BodyType == "multipart" {
			m.say("Press " + m.keyName(actBodyType) + " to change the body type, or " + m.keyName(actAdd) + " to add a field")
			return nil
		}
		return m.editBody(d)
	}
	if strings.HasPrefix(row.key, "gfile:") {
		m.attachFile(d, strings.TrimPrefix(row.key, "gfile:"))
		return nil
	}
	if row.kind == rowOptional {
		m.addOptional(d, row)
		return nil
	}
	value, placeholder := row.value, ""
	switch {
	case row.kind == rowGhost:
		if g, ok := d.suggestion(strings.TrimPrefix(strings.SplitN(row.key, ":", 2)[0], "g"), row.label); ok {
			value = exampleText(g.Suggestion)
		}
	case row.key == "add:header":
		placeholder = "Name: value"
	case row.kind == rowAdd:
		placeholder = "name=value"
	case row.key == "url":
		placeholder = "/path or https://…"
	}
	d.editing = newInput(value, placeholder)
	d.editKey = row.key
	return nil
}

// splitPair reads "name=value" or "Name: value".
func splitPair(text, sep string) (string, string) {
	if i := strings.Index(text, sep); i >= 0 {
		return strings.TrimSpace(text[:i]), strings.TrimSpace(text[i+len(sep):])
	}
	if i := strings.IndexAny(text, "=:"); i >= 0 {
		return strings.TrimSpace(text[:i]), strings.TrimSpace(text[i+1:])
	}
	return strings.TrimSpace(text), ""
}

func (m *Model) commitEdit(d *draft, key, value string) {
	r := &d.request
	kind, rest, _ := strings.Cut(key, ":")
	index, _ := strconv.Atoi(rest)
	switch kind {
	case "url":
		r.URL = strings.TrimSpace(value)
	case "path":
		if r.Path == nil {
			r.Path = map[string]string{}
		}
		r.Path[rest] = value
	case "query":
		if index < len(r.Query) {
			r.Query[index].Value = value
		}
	case "header":
		if index < len(r.Headers) {
			r.Headers[index].Value = value
		}
	case "form":
		if index < len(r.Form) {
			if r.Form[index].File != "" {
				r.Form[index].File = strings.TrimPrefix(value, "@")
			} else {
				r.Form[index].Value = value
			}
		}
	case "var":
		r.Variables[rest] = value
	case "gquery", "dquery", "oquery":
		r.Query = append(r.Query, project.RequestField{Name: rest, Value: value})
		if kind == "oquery" {
			m.ok(rest + " added to the query")
		}
	case "gheader", "dheader", "oheader":
		r.Headers = append(r.Headers, project.RequestField{Name: rest, Value: value})
		if kind == "oheader" {
			m.ok(rest + " added to the headers")
		}
	case "ctype":
		r.ContentType = strings.TrimSpace(value)
	case "gform":
		r.Form = append(r.Form, project.FormField{Name: rest, Value: value})
	case "add":
		if strings.TrimSpace(value) == "" {
			return
		}
		switch rest {
		case "query":
			name, v := splitPair(value, "=")
			r.Query = append(r.Query, project.RequestField{Name: name, Value: v})
		case "header":
			name, v := splitPair(value, ":")
			r.Headers = append(r.Headers, project.RequestField{Name: name, Value: v})
		case "form":
			name, v := splitPair(value, "=")
			f := project.FormField{Name: name, Value: v}
			if strings.HasPrefix(v, "@") {
				f = project.FormField{Name: name, File: strings.TrimPrefix(v, "@")}
			}
			r.Form = append(r.Form, f)
		case "var":
			name, v := splitPair(value, "=")
			if r.Variables == nil {
				r.Variables = map[string]string{}
			}
			r.Variables[name] = v
		}
	}
}

func (m *Model) removeRow(d *draft) {
	row, ok := m.currentRow()
	if !ok {
		return
	}
	r := &d.request
	kind, rest, _ := strings.Cut(row.key, ":")
	index, _ := strconv.Atoi(rest)
	switch kind {
	case "query":
		r.Query = append(r.Query[:index], r.Query[index+1:]...)
	case "header":
		r.Headers = append(r.Headers[:index], r.Headers[index+1:]...)
	case "form":
		r.Form = append(r.Form[:index], r.Form[index+1:]...)
	case "var":
		delete(r.Variables, rest)
	case "ctype":
		r.ContentType = ""
	case "path":
		delete(r.Path, rest)
	case "body":
		if r.BodyFile != "" {
			r.BodyFile = ""
		} else if r.BodyType != "form" && r.BodyType != "multipart" {
			r.Body = ""
		}
	default:
		m.say("Only rows you added, and values you typed, can be removed")
	}
}

func (m *Model) cycleBodyType(d *draft) {
	r := &d.request
	order := []string{"raw", "json", "form", "multipart"}
	current := r.BodyType
	if current == "" {
		current = "raw"
	}
	next := "raw"
	for i, kind := range order {
		if kind == current {
			next = order[(i+1)%len(order)]
		}
	}
	formNow, formNext := current == "form" || current == "multipart", next == "form" || next == "multipart"
	if !formNow && formNext {
		d.stash, r.Body, r.BodyFile = r.Body, "", ""
		r.Form, d.stashForm = d.stashForm, nil
	}
	if formNow && !formNext {
		r.Body, d.stash = d.stash, ""
		d.stashForm, r.Form = r.Form, nil
	}
	r.BodyType = next
	switch next {
	case "json":
		if r.ContentType == "" || r.ContentType == "application/x-www-form-urlencoded" || r.ContentType == "multipart/form-data" {
			r.ContentType = "application/json"
		}
	case "form":
		r.ContentType = "application/x-www-form-urlencoded"
	case "multipart":
		r.ContentType = "multipart/form-data"
	case "raw":
		if r.ContentType == "multipart/form-data" || r.ContentType == "application/x-www-form-urlencoded" {
			r.ContentType = ""
		}
	}
	m.say("Body type: " + bodyLabel(next))
}

func (m *Model) openEndpoint(e project.EndpointMatch) {
	key := "endpoint:" + e.ID
	d := m.drafts[key]
	if d == nil {
		r, guided := project.EndpointDraft(e.Endpoint)
		d = newDraft(key, r)
		d.guided, d.contractType = guided, r.ContentType
		d.label = e.Method + " " + e.Path
		m.drafts[key] = d
	}
	m.show(d)
}

func (m *Model) newRequest() {
	m.scratchN++
	r := project.RequestDraft{Method: "GET", BodyType: "raw", Path: map[string]string{}}
	if choices := m.moduleChoices(); len(choices) > 0 {
		r.Module = choices[0]
	}
	d := newDraft("new:"+strconv.Itoa(m.scratchN), r)
	d.label = "New request"
	m.drafts[d.key] = d
	m.show(d)
	d.editing, d.editKey = newInput("", "/path or https://…"), "url"
}

func (m *Model) show(d *draft) {
	m.req = d
	m.screen = requestScreen
	m.respFocus = false
}

func (m *Model) openCase(c project.CaseResource) *draft {
	d := m.caseDraft(c)
	m.show(d)
	return d
}

func (m *Model) caseDraft(c project.CaseResource) *draft {
	key := "case:" + c.ID
	d := m.drafts[key]
	if d == nil {
		d = newDraft(key, c.Request)
		m.loadCase(d, c)
		m.drafts[key] = d
	}
	return d
}

func (m *Model) loadCase(d *draft, c project.CaseResource) {
	d.request = project.CloneDraft(c.Request)
	if d.request.Path == nil {
		d.request.Path = map[string]string{}
	}
	d.baseline = encodeDraft(d.request)
	d.caseRes = &c
	d.caseEdits = nil
	d.conflict, d.deleted = nil, false
	d.guided = nil
	if e, ok := m.data.endpoints[c.Request.EndpointID]; ok {
		var r project.RequestDraft
		r, d.guided = project.EndpointDraft(*e)
		d.contractType = r.ContentType
	} else {
		d.contractType = ""
	}
}

// reconcileDrafts follows saved requests changed outside the app: clean
// drafts take the new version, edited ones keep their edits and are flagged.
func (m *Model) reconcileDrafts() {
	byID := map[string]project.CaseResource{}
	for _, c := range m.data.cases {
		byID[c.ID] = c
	}
	for _, d := range m.drafts {
		if d.caseRes == nil {
			continue
		}
		current, ok := byID[d.caseRes.ID]
		switch {
		case !ok && !d.deleted:
			d.deleted = true
			if d.dirty() {
				m.say("“" + d.title() + "” was deleted on disk. Your edits are kept; saving creates it again.")
			}
		case ok && current.Revision != d.caseRes.Revision:
			if d.dirty() {
				copy := current
				d.conflict = &copy
				m.say("“" + d.title() + "” changed on disk. Your edits are kept; saving asks how to combine them.")
			} else {
				m.loadCase(d, current)
			}
		case ok:
			d.deleted = false
		}
	}
}

// send sends the request on screen.
func (m *Model) send() tea.Cmd { return m.sendDraft(m.req) }

// sendDraft prepares off the UI goroutine, stops at any safety gate, then
// sends.
func (m *Model) sendDraft(d *draft) tea.Cmd {
	if m.busy != nil {
		m.say("Wait for the running request, or press esc to cancel it")
		return nil
	}
	if d.caseRes != nil {
		c := d.workingCase()
		if err := project.ValidateCase(c); err != nil {
			m.fail(err)
			return nil
		}
	}
	if m.data.activeEnv == "" {
		m.modal = m.envPicker("Choose where to send requests, then press " + m.keyName(actSend) + " again.")
		return nil
	}
	if missing := m.requiredMissing(d); len(missing) > 0 {
		m.warn("Fill " + listNames(missing) + " to send")
		return nil
	}
	request := project.CloneDraft(d.request)
	root, env, creds, key := m.root, m.data.activeEnv, m.credentials, d.key
	return m.waitFor("Preparing the request…", func() applyMsg {
		p, err := project.PrepareRequestWithCredentials(root, env, request, true, creds)
		return func(m *Model) tea.Cmd {
			if err != nil {
				if !m.blockedBy(d, err) {
					m.fail(err)
				}
				return nil
			}
			if p.Classification == "production" {
				m.confirmProduction(d, request, p)
				return nil
			}
			return m.startSend(key, request, "")
		}
	})
}

type exchangeMsg struct {
	key    string
	result project.Exchange
	err    error
	cancel context.CancelFunc
}

func (m *Model) startSend(key string, request project.RequestDraft, confirmation string) tea.Cmd {
	d := m.drafts[key]
	if d == nil {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.busy = &busy{label: "Sending…", cancel: cancel, started: m.clock()}
	d.sending, d.sendStart, d.cancelled, d.bodyDiff = true, m.clock(), 0, nil
	if m.req == d {
		m.respFocus = true
	}
	caseID, draftInputs := "", true
	var validation map[string]any
	if d.caseRes != nil {
		caseID, validation, draftInputs = d.caseRes.ID, d.workingCase().Validation, d.dirty()
	}
	root, env, creds := m.root, m.data.activeEnv, m.credentials
	return func() tea.Msg {
		result, err := project.Send(ctx, root, env, request, project.SendOptions{CaseID: caseID, Draft: draftInputs, Validation: validation, Interactive: true, Confirmation: confirmation, Credentials: creds, NoRedirects: true})
		result.CaseID, result.Draft = caseID, draftInputs
		return exchangeMsg{key, result, err, cancel}
	}
}

func (m *Model) finishSend(msg exchangeMsg) tea.Cmd {
	msg.cancel()
	cancelled := m.busy != nil && m.busy.cancelled && msg.result.Status == 0
	m.busy = nil
	m.refreshCaseRuns()
	d := m.drafts[msg.key]
	if d != nil {
		d.sending = false
		// Something the send needed was missing; nothing left.
		if msg.result.Transport == "not-started" && m.blockedBy(d, msg.err) {
			return nil
		}
		if cancelled {
			// Nothing came back, so there is no response to show.
			d.exchange, d.view, d.cancelled = nil, responseBody{}, max(m.clock().Sub(d.sendStart), time.Millisecond)
			m.warn("Cancelled")
			return nil
		}
	}
	if d != nil && (msg.result.RunID != "" || msg.result.Status != 0) {
		d.setExchange(msg.result)
		d.sendErr = ""
		if msg.result.Status == 0 && msg.result.Failure == nil && msg.err != nil {
			d.sendErr = sentence(m.credentials.Sanitize(msg.err.Error())) + "."
		}
	}
	ex := msg.result
	if ex.Status == 0 {
		if text := failureFlash(ex.Failure); text != "" {
			m.setFlash(text, flashErr)
		} else {
			m.fail(msg.err)
		}
		return nil
	}
	failed := 0
	for _, c := range ex.Checks {
		if c.Outcome == "failed" {
			failed++
		}
	}
	if d != nil {
		m.afterResponse(d, ex)
	}
	text, kind := responseFlash(ex, d != nil && d.view.cut)
	switch {
	case failed > 0 && d != nil && d.key == runKey(ex.CaseID) && d.caseRes != nil:
		m.fail(errors.New(d.caseRes.Name + ": " + failedCheckText(d.caseRes.Validation, ex.Checks)))
	case failed > 0:
		m.fail(fmt.Errorf("%s, %d check%s failed", text, failed, plural(failed, "", "s")))
	case msg.err != nil && kind != flashErr:
		m.fail(fmt.Errorf("%s: %w", text, msg.err))
	case d != nil && d.key == runKey(ex.CaseID) && d.caseRes != nil:
		m.setFlash(d.caseRes.Name+": "+text, kind)
	default:
		m.setFlash(text, kind)
	}
	return nil
}

// save writes a saved request. A new one is named first; one used by
// scenarios says so before it changes under them.
func (m *Model) save(d *draft, asNew bool) tea.Cmd {
	if d.caseRes == nil || asNew {
		m.startNaming(d)
		return nil
	}
	return m.saveCase(d, false, nil)
}

// saveCase writes a saved request's edits, then runs then, if given, once
// they are on disk.
func (m *Model) saveCase(d *draft, confirmed bool, then func(m *Model) tea.Cmd) tea.Cmd {
	c := d.workingCase()
	if !confirmed {
		refs, err := project.CaseReferences(m.root, c.ID)
		if err != nil {
			m.fail(err)
			return nil
		}
		if len(refs) > 0 {
			lines := []string{"Scenarios that run this request will use the new version:", ""}
			for _, name := range m.scenarioNames(refs) {
				lines = append(lines, "  "+name)
			}
			m.modal = (&choiceModal{title: "Change a shared request?", lines: lines, back: m.modal, options: []choiceOption{
				{label: "Keep editing"},
				{label: "Save for every scenario", run: func(m *Model) tea.Cmd { return m.saveCase(d, true, then) }},
			}}).open()
			return nil
		}
	}
	revision := ""
	if !d.deleted {
		revision = d.caseRes.Revision
	}
	saved, err := m.writeDraft(d, revision)
	if err != nil {
		if pe := (*project.Error)(nil); errors.As(err, &pe) && pe.Code == "revision_conflict" {
			m.reconcile(d, then)
			return nil
		}
		m.fail(err)
		return nil
	}
	m.loadCase(d, saved)
	m.sync()
	m.ok("Saved “" + saved.Name + "”")
	if then != nil {
		return then(m)
	}
	return nil
}

func (m *Model) writeDraft(d *draft, revision string) (project.CaseResource, error) {
	c := d.workingCase()
	if c.Name != d.caseRes.Name || !sameEndpoint(c.Request, d.caseRes.Request) || d.deleted {
		cases, err := project.Cases(m.root)
		if err != nil {
			return project.CaseResource{}, err
		}
		if nameTaken(cases, c.Name, c.Request, c.ID) {
			return project.CaseResource{}, project.Fail("invalid_input", "the name %s is already used for %s; names are unique per endpoint", c.Name, m.routeName(c.Request))
		}
	}
	return project.SaveCase(m.root, c, revision, false)
}

// reconcile asks how to combine edits with a version that changed on disk.
func (m *Model) reconcile(d *draft, then func(m *Model) tea.Cmd) {
	back := m.modal
	cancel := func(m *Model) tea.Cmd { m.modal = back; return nil }
	current, err := project.GetCase(m.root, d.caseRes.ID)
	if err != nil {
		m.modal = (&choiceModal{title: "Deleted on disk", back: back, cancel: cancel,
			lines: []string{"“" + d.title() + "” was deleted outside Reqscope.", "Saving it again keeps your edits."},
			options: []choiceOption{
				{label: "Keep editing", run: cancel},
				{label: "Save it again", run: func(m *Model) tea.Cmd { d.deleted = true; return m.saveCase(d, true, then) }},
			}}).open()
		return
	}
	theirs, ours := m.summarise(current.Request), m.summarise(d.request)
	lines := []string{"“" + d.title() + "” changed on disk while you were editing it.", "", bold.Render("On disk")}
	lines = append(lines, theirs...)
	lines = append(lines, "", bold.Render("Yours"))
	lines = append(lines, ours...)
	if changes := d.caseChanges(); len(changes) > 0 {
		lines = append(lines, "", "Keep mine saves your edits to "+listNames(changes)+".")
	}
	keepMine := func(m *Model) tea.Cmd {
		ours := d.workingCase()
		diff := compareCaseDetails(d.caseRes.Case, ours)
		merged := current.Case
		if encodeDraft(d.request) != d.baseline {
			merged.Request = ours.Request
		}
		if diff.name {
			merged.Name = ours.Name
		}
		if diff.checks {
			merged.Validation = ours.Validation
		}
		if diff.rules {
			merged.ComparisonIgnore = ours.ComparisonIgnore
		}
		m.loadCase(d, current)
		d.request, d.caseEdits = merged.Request, &merged
		if d.request.Path == nil {
			d.request.Path = map[string]string{}
		}
		m.modal = back
		return m.saveCase(d, true, then)
	}
	takeTheirs := func(m *Model) tea.Cmd {
		m.modal = nil
		m.loadCase(d, current)
		m.ok("Loaded the version on disk")
		if then != nil {
			return then(m)
		}
		return nil
	}
	m.modal = (&choiceModal{title: "Changed on disk", lines: lines, back: back, cancel: cancel, options: []choiceOption{
		{label: "Keep editing", run: cancel},
		{label: "Keep mine", tag: " — replaces the version on disk", run: keepMine},
		{label: "Take the version on disk", consequence: "your edits are lost", destructive: true, run: takeTheirs},
	}}).open()
}

func (m *Model) summarise(r project.RequestDraft) []string {
	method, path := m.caseRoute(r)
	lines := []string{"  " + methodStyle(method).Render(method) + " " + path}
	for _, f := range r.Query {
		lines = append(lines, quiet.Render("  ?"+f.Name+"="+f.Value))
	}
	for _, f := range r.Headers {
		lines = append(lines, quiet.Render("  "+f.Name+": "+f.Value))
	}
	if r.Body != "" {
		lines = append(lines, quiet.Render("  body: "+clip(strings.ReplaceAll(r.Body, "\n", " "), 60)))
	}
	return lines
}

// editRaw opens the whole request as JSON for anything the form leaves out:
// timeouts, redirects, limits and endpoint links.
func (m *Model) editRaw(d *draft) tea.Cmd {
	b, _ := json.MarshalIndent(d.request, "", "  ")
	return m.editText(string(b)+"\n", "json", func(m *Model, text string) (tea.Cmd, error) {
		var r project.RequestDraft
		if err := project.Decode([]byte(text), &r); err != nil {
			return nil, err
		}
		if r.Path == nil {
			r.Path = map[string]string{}
		}
		d.request = r
		m.ok("Request updated")
		return nil, nil
	})
}

func (m *Model) editBody(d *draft) tea.Cmd {
	r := d.request
	if r.BodyFile != "" || r.BodyType != "raw" && r.BodyType != "json" && r.BodyType != "" {
		m.say("The body editor works on raw and JSON bodies. Press " + m.keyName(actBodyType) + " to change the body type.")
		return nil
	}
	if m.credentials.Sanitize(r.Body) != r.Body {
		m.fail(fmt.Errorf("this body contains a stored credential; replace it with {{secret:name}} before editing it outside Reqscope"))
		return nil
	}
	previous := encodeDraft(d.request)
	ext := "txt"
	if r.BodyType == "json" {
		ext = "json"
	}
	// An empty body starts from the contract's example, so the editor opens
	// on something to change rather than a blank file.
	initial, example := r.Body, false
	if g, ok := d.suggestion("body", "body"); ok && initial == "" && g.Suggestion != nil {
		if s, ok := g.Suggestion.(string); ok {
			initial = s
		} else {
			b, _ := json.MarshalIndent(g.Suggestion, "", "  ")
			initial = string(b) + "\n"
		}
		example = true
	}
	return m.openEditor(d.key, initial, ext, func(text string, err error) tea.Cmd {
		switch {
		case err != nil:
			m.say("The editor closed with an error; the body is unchanged")
		case encodeDraft(d.request) != previous:
			m.say("The request changed while the editor was open; kept the current version")
		case text == d.request.Body:
			m.say("No changes to the body")
		default:
			old := d.request.Body
			d.request.Body = text
			d.bodyDiff = nil
			switch {
			case d.request.BodyType == "json" && !json.Valid([]byte(text)):
				m.fail(fmt.Errorf("the body is not valid JSON yet; press %s to fix it before sending", m.keyName(actBody)))
			case example && text == initial:
				m.ok("Body set from the contract example")
			default:
				// A body started from the example shows what changed in it.
				base := old
				if example {
					base = initial
				}
				if base == "" {
					m.ok("Body updated")
					break
				}
				d.bodyDiff = diffLines(prettyBody(base), prettyBody(text))
				m.ok("Body updated · " + bodyChange(d.bodyDiff))
			}
		}
		return nil
	})
}

// attachFile picks a local file for a multipart field or a raw body.
func (m *Model) attachFile(d *draft, field string) {
	switch d.request.BodyType {
	case "multipart", "raw", "":
	default:
		m.say("Files attach to multipart or raw bodies. Press " + m.keyName(actBodyType) + " to change the body type.")
		return
	}
	choose := func(field string) {
		dir, _ := filepath.Abs(m.root)
		m.modal = newFileModal(dir, func(m *Model, path string) {
			r := &d.request
			if r.BodyType != "multipart" {
				r.BodyType, r.BodyFile, r.Body = "raw", path, ""
				m.ok("The body is now " + filepath.Base(path))
				return
			}
			f := project.FormField{Name: field, File: path}
			for i := range r.Form {
				if r.Form[i].Name == field && r.Form[i].File != "" {
					r.Form[i] = f
					m.ok("Attached " + filepath.Base(path))
					return
				}
			}
			r.Form = append(r.Form, f)
			m.ok("Attached " + filepath.Base(path))
		})
	}
	if d.request.BodyType != "multipart" || field != "" {
		choose(field)
		return
	}
	for _, g := range d.guided {
		if g.In == "file" {
			field = g.Name
			break
		}
	}
	if field == "" {
		field = "file"
	}
	m.modal = &promptModal{title: "Attach a file", label: "choose file", input: newInput(field, "field name"), note: []string{"Which form field should carry the file?"},
		submit: func(m *Model, name string) (tea.Cmd, error) {
			if strings.TrimSpace(name) == "" {
				return nil, project.Fail("invalid_input", "enter a field name")
			}
			choose(strings.TrimSpace(name))
			return nil, nil
		}}
}

// fileModal browses directories for an upload.
type fileModal struct {
	dir     string
	entries []os.DirEntry
	cursor  int
	err     string
	pick    func(m *Model, path string)
}

func newFileModal(dir string, pick func(m *Model, path string)) *fileModal {
	f := &fileModal{dir: dir, pick: pick}
	f.load()
	return f
}

func (f *fileModal) load() {
	entries, err := os.ReadDir(f.dir)
	f.err = ""
	if err != nil {
		f.err = "Cannot read this folder"
		entries = nil
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].IsDir() && !entries[j].IsDir() })
	f.entries, f.cursor = entries, 0
}

func (f *fileModal) preferredWidth() int { return 76 }

func (f *fileModal) update(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.modal = nil
	case "j", "down":
		f.cursor = min(f.cursor+1, max(0, len(f.entries)-1))
	case "k", "up":
		f.cursor = max(0, f.cursor-1)
	case "h", "backspace", "left":
		f.dir = filepath.Dir(f.dir)
		f.load()
	case "enter", "l", "right":
		if len(f.entries) == 0 {
			return nil
		}
		path := filepath.Join(f.dir, f.entries[f.cursor].Name())
		info, err := os.Stat(path)
		if err != nil {
			f.err = "Cannot read that file"
			return nil
		}
		if info.IsDir() {
			f.dir = path
			f.load()
			return nil
		}
		if !info.Mode().IsRegular() || info.Mode().Perm()&0444 == 0 {
			f.err = "Choose a readable file"
			return nil
		}
		m.modal = nil
		f.pick(m, path)
	}
	return nil
}

func (f *fileModal) content(m *Model, width, height int) (string, []string, []string) {
	body := []string{quiet.Render(clip(f.dir, width)), ""}
	rows := max(1, height-3)
	start := max(0, min(f.cursor-rows/2, len(f.entries)-rows))
	for i := start; i < len(f.entries) && i < start+rows; i++ {
		name := f.entries[i].Name()
		style := lipglossPlain
		if f.entries[i].IsDir() {
			name += "/"
			style = accent
		}
		gutter := " "
		if i == f.cursor {
			gutter = accent.Render("›")
		}
		body = append(body, gutter+row([]span{sp(name, style)}, width-1, i == f.cursor))
	}
	if len(f.entries) == 0 {
		body = append(body, quiet.Render("Empty folder"))
	}
	if f.err != "" {
		body = append(body, "", badStyle.Render(f.err))
	}
	return "Choose a file", body, []string{hint("enter", "open or choose"), hint("h", "up a folder"), hint("esc", "cancel")}
}

// copyTarget resolves the request against the active environment and copies
// the credential-sanitized URL, or only its path when pathOnly is set.
func (m *Model) copyTarget(d *draft, pathOnly bool) tea.Cmd {
	return m.copyDestination(project.CloneDraft(d.request), pathOnly, "request")
}

// copyDestination copies where a draft would go. Empty path inputs stay as
// {name} placeholders, so a draft copies before every value is filled in.
func (m *Model) copyDestination(request project.RequestDraft, pathOnly bool, subject string) tea.Cmd {
	if m.data.activeEnv == "" {
		m.say("Choose an environment first so the URL can be resolved")
		return nil
	}
	root, env, creds := m.root, m.data.activeEnv, m.credentials
	return m.waitFor("Resolving the "+subject+"…", func() applyMsg {
		full, path, err := project.DraftDestination(root, env, request, creds)
		return func(m *Model) tea.Cmd {
			if err != nil {
				m.fail(err)
				return nil
			}
			text, what := full, "URL"
			if pathOnly {
				text, what = path, "path"
			}
			m.ok("Copied the " + subject + " " + what)
			return tea.SetClipboard(text)
		}
	})
}
