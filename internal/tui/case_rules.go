package tui

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

const pathExamples = "Examples: $[*].status, $.items[0].id, or /items/0/id"

type checkKind struct {
	id, label string
	fields    []string
}

func caseEditorCurrent(d *draft, revision string) error {
	if d.caseRes.Revision != revision || d.deleted {
		return project.Fail("revision_conflict", "the saved request changed on disk; reopen this list to edit the current version")
	}
	return nil
}

var checkKinds = []checkKind{
	{"status-equals", "Status equals", []string{"Status"}},
	{"status-range", "Status range", []string{"Minimum", "Maximum"}},
	{"header-present", "Header present", []string{"Header"}},
	{"header-equals", "Header equals", []string{"Header", "Value"}},
	{"header-contains", "Header contains", []string{"Header", "Value"}},
	{"json-present", "JSON path present", []string{"Path"}},
	{"json-equals", "JSON path equals", []string{"Path", "JSON value"}},
}

func (m *Model) showChecks(d *draft) {
	c := d.workingCase()
	revision := d.caseRes.Revision
	list := &choiceModal{title: "Checks · " + c.Name, enterLabel: "edit", escLabel: "back",
		lines: []string{quiet.Render("Run after every send. Saved in " + caseFile(c.ID) + ".")}}
	items, _ := c.Validation["assertions"].([]any)
	for i, item := range items {
		a, _ := item.(map[string]any)
		kind, _ := a["kind"].(string)
		for _, k := range checkKinds {
			if k.id == kind {
				category := k.fields[0]
				if category == "Path" {
					category = "JSON path"
				} else if category == "Minimum" {
					category = "Status"
				}
				list.options = append(list.options, choiceOption{label: checkLabel(k, a), meta: category, run: func(m *Model) tea.Cmd {
					m.editCheck(d, revision, list, k, i, a)
					return nil
				}})
				break
			}
		}
	}
	if schema, _ := c.Validation["responseSchema"].(bool); schema {
		list.lines = append(list.lines, quiet.Render("Response matches the contract · edit in request details"))
	}
	list.options = append(list.options, choiceOption{label: "Add check…", run: func(m *Model) tea.Cmd {
		kinds := &choiceModal{title: "Add check", back: list, escLabel: "back"}
		for _, k := range checkKinds {
			kinds.options = append(kinds.options, choiceOption{label: k.label, run: func(m *Model) tea.Cmd {
				m.editCheck(d, revision, kinds, k, -1, nil)
				return nil
			}})
		}
		m.modal = kinds.open()
		return nil
	}})
	m.openRuleList(d, list, m.showChecks)
}

func checkLabel(k checkKind, a map[string]any) string {
	pair := assertionCheck(a)
	switch k.id {
	case "status-equals":
		return "Status is " + valueText(a["value"])
	case "status-range":
		return "Status is " + pair[1]
	case "json-equals":
		return pair[0] + " equals " + checkValueJSON(a)
	case "header-equals":
		return pair[0] + " equals " + valueText(a["value"])
	case "header-contains":
		return pair[0] + " contains " + valueText(a["value"])
	}
	return pair[0] + " is present"
}

func checkValueJSON(a map[string]any) string {
	if raw, ok := a["valueJSON"].(string); ok {
		return raw
	}
	raw, _ := json.Marshal(a["value"])
	return string(raw)
}

func (m *Model) editCheck(d *draft, revision string, back modal, k checkKind, index int, a map[string]any) {
	form := &formModal{title: "Edit check", label: "apply", note: []string{d.title() + " · " + k.label},
		cancel: func(m *Model) tea.Cmd { m.modal = back; return nil }}
	if index < 0 {
		form.title = "Add check"
	} else {
		form.extra = []extraKey{{"ctrl+x", "remove", func(m *Model) tea.Cmd {
			m.removeRule(form, "Remove this check?", func(m *Model) {
				if err := m.stageCheck(d, revision, index, nil); err != nil {
					m.fail(err)
					return
				}
				m.showChecks(d)
			})
			return nil
		}}}
	}
	for _, label := range k.fields {
		value, placeholder := "", ""
		switch label {
		case "Status":
			value, placeholder = valueText(a["value"]), "200"
		case "Minimum":
			value, placeholder = valueText(a["min"]), "200"
		case "Maximum":
			value, placeholder = valueText(a["max"]), "299"
		case "Header":
			value, _ = a["name"].(string)
			placeholder = "Content-Type"
		case "Value":
			value, _ = a["value"].(string)
			placeholder = "application/json"
		case "Path":
			if a != nil {
				value = assertionCheck(a)[0]
			}
			form.note = append(form.note, pathExamples)
			placeholder = "$[*].status"
		case "JSON value":
			if a != nil {
				value = checkValueJSON(a)
			}
			placeholder = `"available"`
		}
		if a == nil {
			value = ""
		}
		form.fields = append(form.fields, &formField{label: label, input: newInput(value, placeholder)})
	}
	form.submit = func(m *Model, f *formModal) (tea.Cmd, error) {
		check := map[string]any{"kind": k.id}
		for _, field := range f.fields {
			value := field.value()
			switch field.label {
			case "Status", "Minimum", "Maximum":
				status, err := strconv.Atoi(strings.TrimSpace(value))
				if err != nil || status < 100 || status > 599 {
					return nil, project.Fail("invalid_input", "status must be a whole number from 100 to 599, such as 200")
				}
				key := map[string]string{"Status": "value", "Minimum": "min", "Maximum": "max"}[field.label]
				check[key] = status
			case "Header":
				check["name"] = strings.TrimSpace(value)
			case "Value":
				check["value"] = value
			case "Path":
				if strings.HasPrefix(value, "/") {
					check["pointer"] = value
				} else if value == "$" && a != nil && a["path"] == nil && (a["pointer"] == nil || a["pointer"] == "") {
					if _, explicit := a["pointer"]; explicit {
						check["pointer"] = ""
					}
				} else {
					check["path"] = strings.TrimSpace(value)
				}
			case "JSON value":
				value = strings.TrimSpace(value)
				if !json.Valid([]byte(value)) {
					return nil, project.Fail("invalid_input", `value must be JSON, such as "available", 42 or true`)
				}
				if existing, ok := a["value"]; ok && value == checkValueJSON(a) {
					check["value"] = existing
				} else {
					check["valueJSON"] = value
				}
			}
		}
		if k.id == "status-range" && check["min"].(int) > check["max"].(int) {
			return nil, project.Fail("invalid_input", "minimum status must not exceed maximum status, as in 200 to 299")
		}
		if err := m.stageCheck(d, revision, index, check); err != nil {
			return nil, err
		}
		m.showChecks(d)
		return nil, nil
	}
	m.modal = form
}

func (m *Model) stageCheck(d *draft, revision string, index int, check map[string]any) error {
	if err := caseEditorCurrent(d, revision); err != nil {
		return err
	}
	c := d.workingCase()
	items, _ := c.Validation["assertions"].([]any)
	items = slices.Clone(items)
	switch {
	case index < 0:
		items = append(items, check)
	case check == nil:
		items = slices.Delete(items, index, index+1)
	default:
		items[index] = check
	}
	c.Validation = maps.Clone(c.Validation)
	if len(items) > 0 {
		if c.Validation == nil {
			c.Validation = map[string]any{}
		}
		c.Validation["assertions"] = items
	} else {
		delete(c.Validation, "assertions")
		if len(c.Validation) == 0 {
			c.Validation = nil
		}
	}
	if err := project.ValidateCase(c); err != nil {
		return err
	}
	d.caseEdits = &c
	return nil
}

func (m *Model) openRuleList(d *draft, list *choiceModal, show func(*draft)) {
	if d.dirty() {
		list.lines = append(list.lines, warnStyle.Render("● Edited and not saved yet"))
		list.options = append(list.options, choiceOption{label: "Save changes", run: func(m *Model) tea.Cmd {
			m.modal = list
			return m.saveCase(d, false, func(m *Model) tea.Cmd { show(d); return nil })
		}})
	}
	list.cancel = func(m *Model) tea.Cmd {
		if d.dirty() && m.screen != requestScreen {
			m.askLeave(d, func(m *Model) tea.Cmd { m.modal = nil; return nil })
			m.modal.(*choiceModal).back = list
		}
		return nil
	}
	m.modal = list.open()
}

func (m *Model) removeRule(back modal, title string, remove func(*Model)) {
	m.modal = (&choiceModal{title: title, back: back, options: []choiceOption{
		{label: "Keep editing"},
		{label: "Remove", destructive: true, consequence: "removed from this request when saved", run: func(m *Model) tea.Cmd {
			remove(m)
			return nil
		}},
	}}).open()
}

type ignoredField struct {
	kind, value string
}

func ruleFields(r project.IgnoreRules) []ignoredField {
	var fields []ignoredField
	for _, group := range []struct {
		kind   string
		values []string
	}{{"pointer", r.JSONPointers}, {"path", r.JSONPaths}, {"header", r.Headers}} {
		for _, value := range group.values {
			fields = append(fields, ignoredField{group.kind, value})
		}
	}
	return fields
}

func ignoredFields(r project.IgnoreRules) []string {
	var names []string
	for _, field := range ruleFields(r) {
		names = append(names, field.label())
	}
	return names
}

func (f ignoredField) label() string {
	if f.kind == "pointer" && f.value == "" {
		return "$"
	}
	return f.value
}

func (m *Model) showRules(d *draft) {
	c := d.workingCase()
	revision := d.caseRes.Revision
	fields := ruleFields(c.ComparisonIgnore)
	list := &choiceModal{title: "Comparison rules · " + c.Name, enterLabel: "edit", escLabel: "back",
		lines: []string{quiet.Render("Ignored fields do not count as differences between runs."), "", section("Ignored")},
		below: m.rulePreview(c)}
	if len(fields) == 0 {
		list.lines = append(list.lines, quiet.Render("No ignored fields."))
	}
	for i, field := range fields {
		area := "body"
		if field.kind == "header" {
			area = "header"
		}
		list.options = append(list.options, choiceOption{label: field.label(), meta: area, run: func(m *Model) tea.Cmd {
			m.editRule(d, revision, list, fields, i, field)
			return nil
		}})
	}
	list.options = append(list.options, choiceOption{label: "Ignore a field…", run: func(m *Model) tea.Cmd {
		kinds := &choiceModal{title: "Ignore a field", back: list, escLabel: "back"}
		for _, kind := range []struct{ id, label string }{{"path", "JSON path"}, {"header", "Header"}} {
			kinds.options = append(kinds.options, choiceOption{label: kind.label, run: func(m *Model) tea.Cmd {
				m.editRule(d, revision, kinds, fields, -1, ignoredField{kind: kind.id})
				return nil
			}})
		}
		m.modal = kinds.open()
		return nil
	}})
	m.openRuleList(d, list, m.showRules)
}

func (m *Model) editRule(d *draft, revision string, back modal, fields []ignoredField, index int, field ignoredField) {
	form := &formModal{title: "Ignore a field", label: "apply", note: []string{d.title()},
		cancel: func(m *Model) tea.Cmd { m.modal = back; return nil }}
	label, example := "Header", "Date"
	if field.kind != "header" {
		label, example = "Path", "$[*].updatedAt"
		form.note = append(form.note, pathExamples)
	}
	if index >= 0 {
		form.title = "Edit ignored field"
		form.extra = []extraKey{{"ctrl+x", "remove", func(m *Model) tea.Cmd {
			m.removeRule(form, "Stop ignoring this field?", func(m *Model) {
				if err := m.stageRules(d, revision, slices.Delete(slices.Clone(fields), index, index+1)); err != nil {
					m.fail(err)
				}
			})
			return nil
		}}}
	}
	value := field.value
	if index >= 0 {
		value = field.label()
	}
	form.fields = []*formField{{label: label, input: newInput(value, example)}}
	form.submit = func(m *Model, f *formModal) (tea.Cmd, error) {
		next := slices.Clone(fields)
		value := f.fields[0].value()
		kind := field.kind
		if kind != "header" {
			kind = "path"
			if strings.HasPrefix(value, "/") {
				kind = "pointer"
			} else if index >= 0 && field.kind == "pointer" && field.value == "" && value == "$" {
				kind, value = "pointer", ""
			}
		}
		if kind != "pointer" {
			value = strings.TrimSpace(value)
		}
		updated := ignoredField{kind: kind, value: value}
		if index < 0 {
			next = append(next, updated)
		} else {
			next[index] = updated
		}
		return nil, m.stageRules(d, revision, next)
	}
	m.modal = form
}

func (m *Model) stageRules(d *draft, revision string, fields []ignoredField) error {
	if err := caseEditorCurrent(d, revision); err != nil {
		return err
	}
	var rules project.IgnoreRules
	for _, field := range fields {
		switch field.kind {
		case "header":
			rules.Headers = append(rules.Headers, field.value)
		case "path":
			rules.JSONPaths = append(rules.JSONPaths, field.value)
		case "pointer":
			rules.JSONPointers = append(rules.JSONPointers, field.value)
		}
	}
	if err := rules.Validate(); err != nil {
		return err
	}
	c := d.workingCase()
	c.ComparisonIgnore = rules
	d.caseEdits = &c
	m.showRules(d)
	return nil
}

func (m *Model) rulePreview(c project.Case) []string {
	lines := []string{section("Effect on the last two runs")}
	history, err := project.History(m.root, c.ID, 2, 0)
	if err != nil {
		return append(lines, badStyle.Render(sentence(err.Error())))
	}
	if len(history.Items) < 2 {
		return append(lines, quiet.Render("Run this request twice to see a preview."))
	}
	beforeID, afterID := history.Items[1].ID, history.Items[0].ID
	without, err := project.CompareRuns(m.root, beforeID, afterID, &project.IgnoreRules{})
	if err != nil {
		return append(lines, badStyle.Render(sentence(err.Error())))
	}
	with, err := project.CompareRuns(m.root, beforeID, afterID, &c.ComparisonIgnore)
	if err != nil {
		return append(lines, badStyle.Render(sentence(err.Error())))
	}
	summary := func(result project.Comparison) string {
		n := len(result.Differences)
		text := fmt.Sprintf("%d difference%s", n, plural(n, "", "s"))
		if n == 1 {
			diff := result.Differences[0]
			text += ": " + diff.Area
			if diff.Path != "" {
				text += " " + diff.Path
			}
		}
		return text
	}
	lines = append(lines, "Without rules   "+summary(without), "With rules      "+summary(with))
	for _, limitation := range with.Limitations {
		if !slices.Contains(without.Limitations, limitation) {
			without.Limitations = append(without.Limitations, limitation)
		}
	}
	for _, limitation := range without.Limitations {
		lines = append(lines, quiet.Render(limitation))
	}
	return lines
}
