package project

import (
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ContractResult is how one response compares with its operation's
// contract. It names what was checked and, as plainly, what was not, so a
// pass never claims more than was compared.
type ContractResult struct {
	// Documented is whether the contract describes this status at all.
	Documented  bool            `json:"documented"`
	Description string          `json:"description,omitempty"`
	Checks      []ContractCheck `json:"checks"`
	// NotValidated lists the contract rules that were not compared.
	NotValidated []ContractGap `json:"notValidated,omitempty"`
}

// ContractCheck is one comparison: "status", "content type", "no body" or
// "body". Outcome is passed, failed, partial (checked apart from the rules
// in NotValidated) or skipped.
type ContractCheck struct {
	Name       string             `json:"name"`
	Outcome    string             `json:"outcome"`
	Mismatches []ContractMismatch `json:"mismatches,omitempty"`
	// Schema is the body schema compared, for naming it on screen.
	Schema map[string]any `json:"-"`
}

// ContractMismatch names where a response differs from the contract.
type ContractMismatch struct {
	Field    string `json:"field"`
	Expected string `json:"expected"`
	Actual   string `json:"actual"`
	// hidden is Actual without the response's value, for redacted bodies.
	hidden string
}

// ContractGap is a contract rule that was not compared, and why.
type ContractGap struct {
	Rule   string `json:"rule"`
	Reason string `json:"reason"`
}

// Failed counts the checks that failed.
func (r *ContractResult) Failed() int {
	n := 0
	for _, c := range r.Checks {
		if c.Outcome == "failed" {
			n++
		}
	}
	return n
}

// Mismatches counts every mismatch across the checks.
func (r *ContractResult) Mismatches() int {
	n := 0
	for _, c := range r.Checks {
		n += len(c.Mismatches)
	}
	return n
}

const maxMismatches = 20

// CheckResponseContract compares a response with the operation it was sent
// to. Without an operation there is no contract, and the result is nil.
func CheckResponseContract(ep *Endpoint, r Exchange) *ContractResult {
	if ep == nil || r.Status == 0 {
		return nil
	}
	result := &ContractResult{Checks: []ContractCheck{}}
	responses := object(ep.Operation["responses"])
	raw, ok := responses[strconv.Itoa(r.Status)]
	for _, key := range []string{fmt.Sprintf("%dXX", r.Status/100), fmt.Sprintf("%dxx", r.Status/100), "default"} {
		if !ok {
			raw, ok = responses[key]
		}
	}
	if !ok {
		result.Checks = append(result.Checks, ContractCheck{Name: "status", Outcome: "failed",
			Mismatches: []ContractMismatch{{Field: "status", Expected: strings.Join(sortedKeys(responses), ", "), Actual: strconv.Itoa(r.Status)}}})
		return result
	}
	response := object(raw)
	result.Documented = true
	result.Description, _ = response["description"].(string)
	result.Checks = append(result.Checks, ContractCheck{Name: "status", Outcome: "passed"})

	media := strings.ToLower(strings.TrimSpace(strings.Split(r.Headers.Get("Content-Type"), ";")[0]))
	hasBody := r.Body != "" || r.Binary || r.BodyWithheld || r.RetainedBytes > 0
	content := object(response["content"])
	schema, swagger := response["schema"]
	switch {
	case len(content) == 0 && !swagger:
		check := ContractCheck{Name: "no body", Outcome: "passed"}
		if hasBody {
			actual := "a body"
			if media != "" {
				actual = media + " body"
			}
			check.Outcome, check.Mismatches = "failed", []ContractMismatch{{Field: "body", Expected: "no body", Actual: actual}}
		}
		result.Checks = append(result.Checks, check)
		return result
	case len(content) > 0:
		if !hasBody {
			result.Checks = append(result.Checks, ContractCheck{Name: "body", Outcome: "failed",
				Mismatches: []ContractMismatch{{Field: "body", Expected: strings.Join(sortedKeys(content), ", "), Actual: "empty body"}}})
			return result
		}
		entry, found := content[media]
		if !found && media != "" {
			entry, found = content[strings.Split(media, "/")[0]+"/*"]
		}
		if !found {
			entry, found = content["*/*"]
		}
		check := ContractCheck{Name: "content type", Outcome: "passed"}
		if !found {
			actual := media
			if actual == "" {
				actual = "none"
			}
			check.Outcome, check.Mismatches = "failed", []ContractMismatch{{Field: "content type", Expected: strings.Join(sortedKeys(content), ", "), Actual: actual}}
			result.Checks = append(result.Checks, check)
			return result
		}
		result.Checks = append(result.Checks, check)
		schema, swagger = object(entry)["schema"]
	}
	if !swagger || (media != "" && !jsonMedia(media)) || r.Binary {
		return result
	}
	s := normalizedSchema(schema)
	check := ContractCheck{Name: "body", Outcome: "passed", Schema: object(schema)}
	switch {
	case r.Truncated:
		check.Outcome = "skipped"
		result.NotValidated = append(result.NotValidated, ContractGap{Rule: "body", Reason: "not kept whole, so not checked"})
	case r.BodyWithheld:
		check.Outcome = "skipped"
		result.NotValidated = append(result.NotValidated, ContractGap{Rule: "body", Reason: "withheld, so not checked"})
	case r.Body == "":
		check.Outcome, check.Mismatches = "failed", []ContractMismatch{{Field: "body", Expected: "JSON", Actual: "empty body"}}
	default:
		body, err := jsonValue(r.Body)
		if err != nil {
			check.Outcome, check.Mismatches = "failed", []ContractMismatch{{Field: "body", Expected: "JSON", Actual: "not valid JSON"}}
			break
		}
		gaps := schemaGaps(s, "body", 0, nil)
		w := &schemaWalk{}
		w.validate(body, s, "body", 0)
		check.Mismatches = w.mismatches
		switch {
		case len(w.mismatches) > 0:
			check.Outcome = "failed"
		case len(gaps) > 0:
			check.Outcome = "partial"
		}
		result.NotValidated = append(result.NotValidated, gaps...)
	}
	result.Checks = append(result.Checks, check)
	return result
}

func jsonMedia(media string) bool {
	return media == "application/json" || strings.HasSuffix(media, "+json")
}

// normalizedSchema gives contract numbers the same lossless form as a body.
func normalizedSchema(raw any) any {
	b, _ := json.Marshal(raw)
	v, err := jsonValue(string(b))
	if err != nil {
		return map[string]any{}
	}
	return v
}

// schemaAnnotations describe a value without constraining it.
var schemaAnnotations = map[string]bool{"title": true, "description": true, "example": true, "examples": true, "default": true, "deprecated": true,
	"readOnly": true, "writeOnly": true, "$schema": true, "$id": true, "$comment": true, "format": true, "xml": true, "externalDocs": true,
	"contentMediaType": true, "contentEncoding": true}

// schemaRules are the keywords a response body is checked against.
var schemaRules = map[string]bool{"type": true, "nullable": true, "required": true, "enum": true, "const": true, "properties": true,
	"items": true, "additionalProperties": true, "minimum": true, "maximum": true, "exclusiveMinimum": true, "exclusiveMaximum": true,
	"multipleOf": true, "minLength": true, "maxLength": true, "pattern": true, "minItems": true, "maxItems": true, "uniqueItems": true,
	"minProperties": true, "maxProperties": true}

// schemaGaps lists the rules in a schema that are not checked, wherever
// they are, so a pass never hides an optional field's unchecked rule.
func schemaGaps(raw any, path string, depth int, out []ContractGap) []ContractGap {
	s, ok := raw.(map[string]any)
	if !ok || depth > 64 {
		return out
	}
	for _, k := range sortedKeys(s) {
		v := s[k]
		switch {
		case schemaAnnotations[k] || strings.HasPrefix(k, "x-"):
		case k == "properties":
			p := object(v)
			for _, name := range sortedKeys(p) {
				out = schemaGaps(p[name], path+"."+name, depth+1, out)
			}
		case k == "items":
			if _, tuple := v.([]any); tuple {
				out = append(out, ContractGap{Rule: path + " items", Reason: "tuple form unsupported"})
			} else {
				out = schemaGaps(v, path+"[]", depth+1, out)
			}
		case k == "additionalProperties":
			out = schemaGaps(v, path+".*", depth+1, out)
		case k == "pattern":
			if _, err := compilePattern(v); err != "" {
				out = append(out, ContractGap{Rule: path + " pattern", Reason: err})
			}
		case schemaRules[k]:
		default:
			out = append(out, ContractGap{Rule: path + " " + k, Reason: "unsupported"})
		}
	}
	return out
}

// compilePattern compiles a contract pattern, or says why it cannot be used.
func compilePattern(v any) (*regexp.Regexp, string) {
	text, ok := v.(string)
	if !ok {
		return nil, "pattern is not text"
	}
	re, err := regexp.Compile(text)
	if err != nil {
		for _, look := range []string{"(?=", "(?!", "(?<=", "(?<!"} {
			if strings.Contains(text, look) {
				return nil, "lookahead unsupported"
			}
		}
		return nil, "pattern syntax unsupported"
	}
	return re, ""
}

type schemaWalk struct {
	mismatches []ContractMismatch
}

// miss records a mismatch, or returns nil once enough are recorded.
func (w *schemaWalk) miss(field, expected, actual string) *ContractMismatch {
	if len(w.mismatches) >= maxMismatches {
		return nil
	}
	w.mismatches = append(w.mismatches, ContractMismatch{Field: field, Expected: expected, Actual: actual})
	return &w.mismatches[len(w.mismatches)-1]
}

// missValue records a mismatch whose actual text shows the value v.
func (w *schemaWalk) missValue(field, expected, actual string, v any) {
	if m := w.miss(field, expected, actual); m != nil {
		m.hidden = typeName(v)
	}
}

// validate compares a value with the checked rules of its schema.
func (w *schemaWalk) validate(v any, raw any, path string, depth int) {
	if b, ok := raw.(bool); ok {
		if !b {
			w.missValue(path, "nothing", jsonText(v), v)
		}
		return
	}
	s, ok := raw.(map[string]any)
	if !ok || depth > 64 {
		return
	}
	if t, ok := s["type"]; ok && !(v == nil && s["nullable"] == true) {
		kinds := anyList(t)
		if kinds == nil {
			kinds = []any{t}
		}
		valid := false
		var names []string
		for _, kind := range kinds {
			valid = valid || matchesSchemaType(v, kind)
			names = append(names, fmt.Sprint(kind))
		}
		if s["nullable"] == true {
			names = append(names, "null")
		}
		if !valid {
			w.missValue(path, strings.Join(names, " or "), typeName(v)+valueSuffix(v), v)
			return
		}
	}
	if expected, ok := s["const"]; ok && !typedEqual(v, expected) {
		w.missValue(path, jsonText(expected), jsonText(v), v)
	}
	if enum, ok := s["enum"].([]any); ok {
		found := false
		var options []string
		for _, e := range enum {
			found = found || typedEqual(v, e)
			options = append(options, jsonText(e))
		}
		if !found {
			w.missValue(path, "one of "+strings.Join(options, ", "), jsonText(v), v)
		}
	}
	switch x := v.(type) {
	case string:
		n := utf8.RuneCountInString(x)
		if limit, ok := ruleInt(s["minLength"]); ok && n < limit {
			w.miss(path, fmt.Sprintf("at least %d character%s", limit, plural(limit)), fmt.Sprintf("%d character%s", n, plural(n)))
		}
		if limit, ok := ruleInt(s["maxLength"]); ok && n > limit {
			w.miss(path, fmt.Sprintf("at most %d character%s", limit, plural(limit)), fmt.Sprintf("%d character%s", n, plural(n)))
		}
		if p, ok := s["pattern"]; ok {
			if re, _ := compilePattern(p); re != nil && !re.MatchString(x) {
				w.missValue(path, "matches "+fmt.Sprint(p), jsonText(x), x)
			}
		}
	case json.Number:
		n, ok := new(big.Rat).SetString(string(x))
		if !ok {
			break
		}
		bound := func(key string) (*big.Rat, string, bool) {
			b, ok := s[key].(json.Number)
			if !ok {
				return nil, "", false
			}
			r, ok := new(big.Rat).SetString(string(b))
			return r, string(b), ok
		}
		if min, text, ok := bound("minimum"); ok {
			if s["exclusiveMinimum"] == true && n.Cmp(min) <= 0 {
				w.missValue(path, "> "+text, string(x), x)
			} else if n.Cmp(min) < 0 {
				w.missValue(path, "≥ "+text, string(x), x)
			}
		}
		if max, text, ok := bound("maximum"); ok {
			if s["exclusiveMaximum"] == true && n.Cmp(max) >= 0 {
				w.missValue(path, "< "+text, string(x), x)
			} else if n.Cmp(max) > 0 {
				w.missValue(path, "≤ "+text, string(x), x)
			}
		}
		if min, text, ok := bound("exclusiveMinimum"); ok && n.Cmp(min) <= 0 {
			w.missValue(path, "> "+text, string(x), x)
		}
		if max, text, ok := bound("exclusiveMaximum"); ok && n.Cmp(max) >= 0 {
			w.missValue(path, "< "+text, string(x), x)
		}
		if m, text, ok := bound("multipleOf"); ok && m.Sign() != 0 && !new(big.Rat).Quo(n, m).IsInt() {
			w.missValue(path, "multiple of "+text, string(x), x)
		}
	case map[string]any:
		for _, name := range anyList(s["required"]) {
			if _, exists := x[fmt.Sprint(name)]; !exists {
				w.miss(path+"."+fmt.Sprint(name), "required", "missing")
			}
		}
		if limit, ok := ruleInt(s["minProperties"]); ok && len(x) < limit {
			w.miss(path, fmt.Sprintf("at least %d field%s", limit, plural(limit)), fmt.Sprintf("%d field%s", len(x), plural(len(x))))
		}
		if limit, ok := ruleInt(s["maxProperties"]); ok && len(x) > limit {
			w.miss(path, fmt.Sprintf("at most %d field%s", limit, plural(limit)), fmt.Sprintf("%d field%s", len(x), plural(len(x))))
		}
		properties := object(s["properties"])
		for _, name := range sortedKeys(x) {
			if child, exists := properties[name]; exists {
				w.validate(x[name], child, path+"."+name, depth+1)
			} else if child, exists := s["additionalProperties"]; exists {
				if child == false {
					w.missValue(path+"."+name, "no such field", jsonText(x[name]), x[name])
				} else {
					w.validate(x[name], child, path+"."+name, depth+1)
				}
			}
		}
	case []any:
		if limit, ok := ruleInt(s["minItems"]); ok && len(x) < limit {
			w.miss(path, fmt.Sprintf("at least %d item%s", limit, plural(limit)), fmt.Sprintf("%d item%s", len(x), plural(len(x))))
		}
		if limit, ok := ruleInt(s["maxItems"]); ok && len(x) > limit {
			w.miss(path, fmt.Sprintf("at most %d item%s", limit, plural(limit)), fmt.Sprintf("%d item%s", len(x), plural(len(x))))
		}
		if s["uniqueItems"] == true {
		unique:
			for i := range x {
				for j := 0; j < i; j++ {
					if typedEqual(x[i], x[j]) {
						w.miss(fmt.Sprintf("%s[%d]", path, i), "unique items", "repeats item "+strconv.Itoa(j))
						break unique
					}
				}
			}
		}
		if child, ok := s["items"].(map[string]any); ok {
			for i, item := range x {
				w.validate(item, child, fmt.Sprintf("%s[%d]", path, i), depth+1)
			}
		}
	}
}

func matchesSchemaType(v, kind any) bool {
	switch kind {
	case "null":
		return v == nil
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "number":
		_, ok := v.(json.Number)
		return ok
	case "integer":
		n, ok := v.(json.Number)
		if !ok {
			return false
		}
		r, ok := new(big.Rat).SetString(string(n))
		return ok && r.IsInt()
	}
	return false
}

func typeName(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case bool:
		return "boolean"
	case json.Number:
		if matchesSchemaType(x, "integer") {
			return "integer"
		}
		return "number"
	case map[string]any:
		return "object"
	case []any:
		return "array"
	}
	return "value"
}

// valueSuffix shows short scalar values after their type.
func valueSuffix(v any) string {
	switch v.(type) {
	case nil, map[string]any, []any:
		return ""
	}
	return " " + jsonText(v)
}

// jsonText is a value as JSON, cut short for one line.
func jsonText(v any) string {
	switch v.(type) {
	case map[string]any:
		return "object"
	case []any:
		return "array"
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	text := string(b)
	if utf8.RuneCountInString(text) > 40 {
		text = string([]rune(text)[:39]) + "…"
	}
	return text
}

func ruleInt(v any) (int, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := strconv.Atoi(string(n))
	return i, err == nil
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
