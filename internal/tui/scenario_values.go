package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

// Passing values between steps (v2 07): pick a value a step got back and
// the field of a later step it goes in. Reqscope names the value, keeps
// where it came from and writes it into the field; nobody types a path or
// a {{name}}.

// valueField is one value a step's response gives.
type valueField struct {
	step    int
	pointer string
	value   string
	// example is set when the value is the contract's example, not one a
	// run got back.
	example bool
}

// stepField is a field of a step's request a value can go in.
type stepField struct {
	// kind is path, query, header, form or body; value is a {{name}} a
	// saved request already uses.
	kind  string
	name  string
	index int
	// pointer locates a body field.
	pointer string
	current string
}

func (f stepField) words() string {
	switch f.kind {
	case "path":
		return "{" + f.name + "} in the path"
	case "query":
		return f.name + " in the query"
	case "header":
		return f.name + " header"
	case "form":
		return f.name + " in the form"
	case "body":
		return displayPointer(f.pointer) + " in the body"
	}
	return f.name
}

// stepValues are the values step i gave in the scenario's last run, or the
// contract's example response when it hasn't run.
func (m *Model) stepValues(s project.Scenario, i int) []valueField {
	st := s.Steps[i]
	if run, ok := m.data.scenarioRuns[s.ID]; ok && run.Scenario != nil {
		for _, rs := range run.Scenario.Steps {
			if rs.ID != st.ID || rs.Exchange.RunID == "" {
				continue
			}
			if r, err := project.GetRun(m.root, rs.Exchange.RunID); err == nil && !r.Response.Binary && !r.Response.BodyWithheld && !r.Response.Truncated {
				var body any
				if json.Unmarshal([]byte(r.Response.Body), &body) == nil {
					if fields := leafValues(body, i, false); len(fields) > 0 {
						return fields
					}
				}
			}
		}
	}
	_, r, ok := m.stepRequest(st)
	ep, linked := m.data.endpoints[r.EndpointID]
	if !ok || !linked {
		return nil
	}
	samples := project.ResponseSamples(*ep)
	for _, code := range sortedKeys(samples) {
		if strings.HasPrefix(code, "2") {
			return leafValues(samples[code], i, true)
		}
	}
	return nil
}

// leafValues lists the text, number and true/false values in a response,
// four levels deep, reading the first item of each list.
func leafValues(body any, step int, example bool) []valueField {
	var out []valueField
	var walk func(v any, pointer string, depth int)
	walk = func(v any, pointer string, depth int) {
		if depth > 4 || len(out) >= 200 {
			return
		}
		switch t := v.(type) {
		case map[string]any:
			for _, k := range sortedKeys(t) {
				walk(t[k], pointer+"/"+strings.NewReplacer("~", "~0", "/", "~1").Replace(k), depth+1)
			}
		case []any:
			if len(t) > 0 {
				walk(t[0], pointer+"/0", depth+1)
			}
		case nil:
		default:
			text := fmt.Sprint(t)
			if s, ok := t.(string); ok {
				text = s
			}
			if strings.Contains(text, "[REDACTED]") {
				return
			}
			out = append(out, valueField{step: step, pointer: pointer, value: text, example: example})
		}
	}
	walk(body, "", 0)
	return out
}

var urlParam = regexp.MustCompile(`\{([^{}]+)\}`)

// stepFields are the fields of a step's request a value can go in: every
// field of its own request, or the {{names}} a saved request already uses.
func (m *Model) stepFields(st project.ScenarioStep) []stepField {
	_, r, ok := m.stepRequest(st)
	if !ok {
		return nil
	}
	if st.Request == nil {
		var out []stepField
		for _, name := range templateNames(r) {
			out = append(out, stepField{kind: "value", name: name})
		}
		return out
	}
	var out []stepField
	seen := map[string]bool{}
	for _, match := range urlParam.FindAllStringSubmatch(strings.ReplaceAll(strings.ReplaceAll(r.URL, "{{", "\x00"), "}}", "\x01"), -1) {
		name := match[1]
		if !seen[name] {
			seen[name] = true
			out = append(out, stepField{kind: "path", name: name, current: r.Path[name]})
		}
	}
	for _, name := range sortedKeys(r.Path) {
		if !seen[name] {
			out = append(out, stepField{kind: "path", name: name, current: r.Path[name]})
		}
	}
	for i, q := range r.Query {
		out = append(out, stepField{kind: "query", name: q.Name, index: i, current: q.Value})
	}
	for i, h := range r.Headers {
		out = append(out, stepField{kind: "header", name: h.Name, index: i, current: h.Value})
	}
	if r.BodyType == "form" || r.BodyType == "multipart" {
		for i, f := range r.Form {
			if f.File == "" {
				out = append(out, stepField{kind: "form", name: f.Name, index: i, current: f.Value})
			}
		}
	} else if body, err := decodeOrdered(r.Body); err == nil {
		for _, leaf := range orderedLeaves(body, "", 0) {
			parts := strings.Split(leaf.pointer, "/")
			out = append(out, stepField{kind: "body", name: parts[len(parts)-1], pointer: leaf.pointer, current: leaf.text})
		}
	}
	return out
}

// normalName is a name to compare by: petId, pet_id and PetID match.
func normalName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// matchScore says how surely a value fills a field: 3 for the same name,
// 2 for an id into a field named somethingId.
func matchScore(v valueField, f stepField) int {
	parts := strings.Split(v.pointer, "/")
	from, to := normalName(parts[len(parts)-1]), normalName(f.name)
	switch {
	case from == "" || to == "":
		return 0
	case from == to:
		return 3
	case from == "id" && strings.HasSuffix(to, "id"):
		return 2
	}
	return 0
}

// filled says whether a field already gets a value from an earlier step.
func filled(f stepField) bool { return strings.Contains(f.current, "{{") }

// valueSuggestion is a value an earlier step gives that plainly fills a
// field of step to.
type valueSuggestion struct {
	from  valueField
	field stepField
}

// suggestValues finds, for each field of step i not yet filled from
// another step, the nearest earlier value that matches it best.
func (m *Model) suggestValues(s project.Scenario, i int) []valueSuggestion {
	steps := m.normalizeSteps(s.Steps)
	var out []valueSuggestion
	fields := m.stepFields(steps[i])
	values := map[int][]valueField{}
	for _, f := range fields {
		if filled(f) || f.kind == "header" {
			continue
		}
		if _, bound := steps[i].Bindings[f.name]; f.kind == "value" && bound {
			continue
		}
		best, score := valueField{}, 0
		for j := i - 1; j >= 0; j-- {
			if values[j] == nil {
				values[j] = m.stepValues(s, j)
			}
			for _, v := range values[j] {
				if sc := matchScore(v, f); sc > score {
					best, score = v, sc
				}
			}
			if score == 3 {
				break
			}
		}
		if score >= 2 {
			out = append(out, valueSuggestion{best, f})
		}
		if len(out) == 3 {
			break
		}
	}
	return out
}

// valueWords names a value for people: id from step 1.
func valueWords(v valueField) string {
	return fmt.Sprintf("%s from step %d", displayPointer(v.pointer), v.step+1)
}

// fillFromEarlier picks the field of step i to fill, then the value.
func (m *Model) fillFromEarlier(i int) {
	st := m.scen.s.Steps[i]
	fields := m.stepFields(st)
	if len(fields) == 0 {
		if st.Request == nil {
			m.say("This saved request has no {{name}} to fill. Copy it into the scenario to pick any field.")
		} else {
			m.say("This step's request has no fields yet. Edit the request first.")
		}
		return
	}
	p := &pickerModal{title: m.stepTitle(i), filter: newInput("", "type to find"), width: 84,
		note: "Which field gets a value from an earlier step?",
		pick: func(m *Model, k int) tea.Cmd { m.pickValueFor(i, fields[k]); return nil }}
	for _, f := range fields {
		detail := f.current
		if detail == "" {
			detail = "empty"
		}
		p.items = append(p.items, pickItem{label: f.words(), detail: clip(detail, 40)})
	}
	m.modal = p
}

// pickValueFor picks the earlier value that goes in field f of step i:
// the likeliest first, each with what it was last time.
func (m *Model) pickValueFor(i int, f stepField) {
	s := m.scen.s
	var values []valueField
	for j := i - 1; j >= 0; j-- {
		values = append(values, m.stepValues(s, j)...)
	}
	if len(values) == 0 {
		c := &choiceModal{title: m.stepTitle(i), lines: []string{"Reqscope doesn't know yet what the earlier steps get back.", quiet.Render("Run the scenario once, then pick the value.")}}
		if m.scen.revision != "" {
			c.options = append(c.options, choiceOption{label: "Run now", run: func(m *Model) tea.Cmd { return m.runScenarioByID(s.ID) }})
		}
		c.options = append(c.options,
			choiceOption{label: "Type where it is in the response…", run: func(m *Model) tea.Cmd { m.typedValueForm(i, f); return nil }},
			choiceOption{label: "Back to steps"})
		m.modal = c.open()
		return
	}
	sort.SliceStable(values, func(a, b int) bool { return matchScore(values[a], f) > matchScore(values[b], f) })
	note := "Which value goes in " + f.words() + "?"
	if values[0].example {
		note += " Values shown are the contract's examples until the scenario runs."
	}
	p := &pickerModal{title: m.stepTitle(i), filter: newInput("", "type to find"), width: 84, note: note,
		pick: func(m *Model, k int) tea.Cmd {
			if k == len(values) {
				m.typedValueForm(i, f)
				return nil
			}
			m.passValue(values[k], i, f)
			return nil
		}}
	for _, v := range values {
		name, _, _ := m.stepRequest(s.Steps[v.step])
		p.items = append(p.items, pickItem{label: displayPointer(v.pointer), detail: clip(v.value, 28) + " · step " + strconv.Itoa(v.step+1) + " " + name})
	}
	p.items = append(p.items, pickItem{label: "Type where it is in the response…", style: quiet})
	m.modal = p
}

// typedValueForm takes where a value is in an earlier step's response, as
// words such as id or items[0].id, when Reqscope can't list it.
func (m *Model) typedValueForm(i int, f stepField) {
	var choices, names []string
	for j := i - 1; j >= 0; j-- {
		name, _, _ := m.stepRequest(m.scen.s.Steps[j])
		choices = append(choices, strconv.Itoa(j))
		names = append(names, fmt.Sprintf("Step %d · %s", j+1, name))
	}
	where := &formField{label: "Where", input: newInput("", "id"), note: "in the response body, such as id or items[0].id"}
	from := &formField{label: "From", choices: choices, names: names, cycle: true}
	m.modal = &formModal{title: m.stepTitle(i), label: "use it", fields: []*formField{where, from},
		note: []string{"Which value goes in " + f.words() + "?"},
		submit: func(m *Model, form *formModal) (tea.Cmd, error) {
			pointer := toPointer(where.value())
			if pointer == "" {
				return nil, project.Fail("invalid_input", "say where the value is, such as id")
			}
			j, _ := strconv.Atoi(from.value())
			m.passValue(valueField{step: j, pointer: pointer}, i, f)
			return nil, nil
		}}
}

// valueName is the name a value passes under: the field's own name, unless
// another value already has it.
func valueName(steps []project.ScenarioStep, from int, pointer, want string) string {
	for name, p := range steps[from].Extracts {
		if p == pointer {
			return name
		}
	}
	base := identifier(want)
	taken := func(n string) bool {
		return slices.ContainsFunc(steps, func(st project.ScenarioStep) bool { return slices.Contains(stepSets(st), n) })
	}
	name := base
	for k := 2; taken(name); k++ {
		name = base + strconv.Itoa(k)
	}
	return name
}

// identifier makes a value name from a field name: X-Request-Id is
// xRequestId.
func identifier(s string) string {
	var b strings.Builder
	upper := false
	for _, r := range s {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_':
			if upper && b.Len() > 0 {
				r = unicode.ToUpper(r)
			} else if b.Len() == 0 {
				r = unicode.ToLower(r)
			}
			b.WriteRune(r)
			upper = false
		default:
			upper = true
		}
	}
	if b.Len() == 0 {
		return "value"
	}
	return b.String()
}

// passValue has step v.step pass the value and step i use it in field f.
func (m *Model) passValue(v valueField, i int, f stepField) {
	e := m.scen
	steps := slices.Clone(e.s.Steps)
	from := steps[v.step]
	name := valueName(steps, v.step, v.pointer, f.name)
	extracts := map[string]string{}
	for k, p := range from.Extracts {
		extracts[k] = p
	}
	extracts[name] = v.pointer
	steps[v.step].Extracts = extracts
	to := steps[i]
	if to.Request == nil {
		bindings := map[string]project.ScenarioBinding{}
		for k, b := range to.Bindings {
			bindings[k] = b
		}
		bindings[f.name] = project.ScenarioBinding{StepID: from.ID, Extract: name}
		steps[i].Bindings = bindings
	} else {
		r, err := fillField(*to.Request, f, name, v)
		if err != nil {
			m.fail(err)
			return
		}
		steps[i].Request = &r
	}
	previous := e.s.Steps
	e.s.Steps = steps
	if err := m.saveScenarioDraft(); err != nil {
		e.s.Steps = previous
		m.fail(err)
		return
	}
	m.ok(fmt.Sprintf("Step %d now uses %s for %s", i+1, valueWords(v), f.words()))
}

// fillField writes {{name}} into field f of r.
func fillField(r project.RequestDraft, f stepField, name string, v valueField) (project.RequestDraft, error) {
	r = project.CloneDraft(r)
	ref := "{{" + name + "}}"
	switch f.kind {
	case "path":
		if r.Path == nil {
			r.Path = map[string]string{}
		}
		r.Path[f.name] = ref
	case "query":
		r.Query[f.index].Value = ref
	case "header":
		r.Headers[f.index].Value = ref
	case "form":
		r.Form[f.index].Value = ref
	case "body":
		body, err := decodeOrdered(r.Body)
		if err != nil {
			return r, project.Fail("invalid_input", "the body isn't JSON, so Reqscope can't place the value; edit the request instead")
		}
		_, isText := orderedGet(body, f.pointer).(string)
		body = orderedSet(body, f.pointer, placeholder{name: name, quoted: isText || !looksScalar(v.value)})
		r.Body = encodeOrdered(body)
	}
	return r, nil
}

// looksScalar says whether a value can stand in JSON unquoted.
func looksScalar(s string) bool {
	if s == "true" || s == "false" || s == "null" {
		return true
	}
	_, err := strconv.ParseFloat(s, 64)
	return err == nil
}

// passedMenu is what can be done with a value a step passes on.
func (m *Model) passedMenu(i int, name string) {
	e := m.scen
	st := e.s.Steps[i]
	var users []string
	for j, other := range m.normalizeSteps(e.s.Steps) {
		for _, b := range other.Bindings {
			if b.StepID == st.ID && b.Extract == name {
				users = append(users, strconv.Itoa(j+1))
				break
			}
		}
	}
	lines := []string{"Passes " + displayPointer(st.Extracts[name]) + " as " + name + "."}
	if len(users) > 0 {
		lines = append(lines, quiet.Render("Used by step "+strings.Join(users, ", ")+"."))
	}
	m.modal = (&choiceModal{title: m.stepTitle(i), lines: lines, options: []choiceOption{
		{label: "Keep it"},
		{label: "Type where it is in the response…", run: func(m *Model) tea.Cmd { m.valueForm(i, name); return nil }},
		{label: "Stop passing it", consequence: "later steps lose it", destructive: true, run: func(m *Model) tea.Cmd {
			steps := slices.Clone(e.s.Steps)
			extracts := map[string]string{}
			for k, p := range steps[i].Extracts {
				if k != name {
					extracts[k] = p
				}
			}
			if len(extracts) == 0 {
				extracts = nil
			}
			steps[i].Extracts = extracts
			previous := e.s.Steps
			e.s.Steps = steps
			if err := m.saveScenarioDraft(); err != nil {
				e.s.Steps = previous
				m.fail(err)
			}
			return nil
		}},
	}}).open()
}

// An ordered JSON value keeps a body's fields in the order they were
// written, so placing a value changes nothing else.
type jsonMember struct {
	key   string
	value any
}
type jsonObject []jsonMember

type placeholder struct {
	name   string
	quoted bool
}

func decodeOrdered(text string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	v, err := decodeValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("trailing data")
	}
	return v, nil
}

func decodeValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch tok {
	case json.Delim('{'):
		obj := jsonObject{}
		for dec.More() {
			k, err := dec.Token()
			if err != nil {
				return nil, err
			}
			v, err := decodeValue(dec)
			if err != nil {
				return nil, err
			}
			obj = append(obj, jsonMember{k.(string), v})
		}
		_, err := dec.Token()
		return obj, err
	case json.Delim('['):
		list := []any{}
		for dec.More() {
			v, err := decodeValue(dec)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		_, err := dec.Token()
		return list, err
	}
	return tok, nil
}

type orderedLeaf struct{ pointer, text string }

// orderedLeaves lists a body's fields that hold a single value, three levels
// deep.
func orderedLeaves(v any, pointer string, depth int) []orderedLeaf {
	switch t := v.(type) {
	case jsonObject:
		if depth >= 3 {
			return nil
		}
		var out []orderedLeaf
		for _, mem := range t {
			out = append(out, orderedLeaves(mem.value, pointer+"/"+strings.NewReplacer("~", "~0", "/", "~1").Replace(mem.key), depth+1)...)
		}
		return out
	case []any:
		return nil
	case nil:
		if pointer == "" {
			return nil
		}
		return []orderedLeaf{{pointer, "null"}}
	}
	if pointer == "" {
		return nil
	}
	return []orderedLeaf{{pointer, fmt.Sprint(v)}}
}

func pointerKeys(pointer string) []string {
	var out []string
	for _, k := range strings.Split(strings.TrimPrefix(pointer, "/"), "/") {
		out = append(out, strings.NewReplacer("~1", "/", "~0", "~").Replace(k))
	}
	return out
}

func orderedGet(v any, pointer string) any {
	for _, k := range pointerKeys(pointer) {
		obj, ok := v.(jsonObject)
		if !ok {
			return nil
		}
		i := slices.IndexFunc(obj, func(mem jsonMember) bool { return mem.key == k })
		if i < 0 {
			return nil
		}
		v = obj[i].value
	}
	return v
}

func orderedSet(v any, pointer string, value any) any {
	keys := pointerKeys(pointer)
	var set func(v any, keys []string) any
	set = func(v any, keys []string) any {
		if len(keys) == 0 {
			return value
		}
		obj, _ := v.(jsonObject)
		obj = slices.Clone(obj)
		i := slices.IndexFunc(obj, func(mem jsonMember) bool { return mem.key == keys[0] })
		if i < 0 {
			obj = append(obj, jsonMember{key: keys[0]})
			i = len(obj) - 1
		}
		obj[i].value = set(obj[i].value, keys[1:])
		return obj
	}
	return set(v, keys)
}

// encodeOrdered writes an ordered value as indented JSON, a placeholder as
// its {{name}}.
func encodeOrdered(v any) string {
	var b strings.Builder
	var write func(v any, indent string)
	write = func(v any, indent string) {
		switch t := v.(type) {
		case jsonObject:
			if len(t) == 0 {
				b.WriteString("{}")
				return
			}
			b.WriteString("{\n")
			for i, mem := range t {
				b.WriteString(indent + "  ")
				b.WriteString(quoteJSON(mem.key) + ": ")
				write(mem.value, indent+"  ")
				if i < len(t)-1 {
					b.WriteString(",")
				}
				b.WriteString("\n")
			}
			b.WriteString(indent + "}")
		case []any:
			if len(t) == 0 {
				b.WriteString("[]")
				return
			}
			b.WriteString("[\n")
			for i, item := range t {
				b.WriteString(indent + "  ")
				write(item, indent+"  ")
				if i < len(t)-1 {
					b.WriteString(",")
				}
				b.WriteString("\n")
			}
			b.WriteString(indent + "]")
		case placeholder:
			if t.quoted {
				b.WriteString("\"{{" + t.name + "}}\"")
			} else {
				b.WriteString("{{" + t.name + "}}")
			}
		case string:
			b.WriteString(quoteJSON(t))
		case nil:
			b.WriteString("null")
		default:
			b.WriteString(fmt.Sprint(t))
		}
	}
	write(v, "")
	return b.String()
}

func quoteJSON(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.Encode(s)
	return strings.TrimSuffix(buf.String(), "\n")
}
