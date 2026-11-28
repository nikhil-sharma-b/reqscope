package project

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
)

// IgnoreRules apply only to comparisons. A pointer suppresses the value at that
// exact path, including its children. JSON paths may select multiple values;
// header names are case-insensitive.
type IgnoreRules struct {
	JSONPointers []string `json:"jsonPointers,omitempty" yaml:"jsonPointers,omitempty"`
	JSONPaths    []string `json:"jsonPaths,omitempty" yaml:"jsonPaths,omitempty"`
	Headers      []string `json:"headers,omitempty" yaml:"headers,omitempty"`
}

func (r IgnoreRules) Validate() error {
	if len(r.JSONPointers)+len(r.JSONPaths)+len(r.Headers) > 100 {
		return Fail("invalid_input", "at most 100 comparison ignore rules are supported")
	}
	for _, p := range r.JSONPointers {
		if !validPointer(p) || len(p) > 1024 {
			return Fail("invalid_input", "invalid comparison JSON Pointer; use a path such as /items/0/id")
		}
	}
	for _, p := range r.JSONPaths {
		if _, err := parseJSONPath(p); err != nil {
			return err
		}
	}
	for _, h := range r.Headers {
		if !validHeaderName(h) || len(h) > 128 {
			return Fail("invalid_input", "invalid comparison header name; use a name such as Content-Type")
		}
	}
	return nil
}

type RunIdentity struct {
	ID             string    `json:"id"`
	Environment    string    `json:"environment"`
	ContractDigest string    `json:"contractDigest"`
	InputDigest    string    `json:"inputDigest"`
	RetainedBytes  int       `json:"retainedBytes"`
	Binary         bool      `json:"binary"`
	Truncated      bool      `json:"truncated"`
	BodyWithheld   bool      `json:"bodyWithheld"`
	Method         string    `json:"-"`
	Route          string    `json:"-"`
	Status         int       `json:"-"`
	StartedAt      time.Time `json:"-"`
}
type Difference struct {
	Area   string `json:"area"`
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	Before any    `json:"before"`
	After  any    `json:"after"`
}
type Comparison struct {
	CaseID      string       `json:"caseId"`
	Before      RunIdentity  `json:"before"`
	After       RunIdentity  `json:"after"`
	BodyFormat  string       `json:"bodyFormat"`
	Ignore      IgnoreRules  `json:"ignore"`
	Differences []Difference `json:"differences"`
	Limitations []string     `json:"limitations"`
}

func identity(r Run) RunIdentity {
	route := r.Route
	if route == "" {
		route = r.Request.Destination
	}
	return RunIdentity{ID: r.ID, Environment: comparisonClip(r.Environment, 512), ContractDigest: r.ContractDigest,
		InputDigest: r.InputDigest, RetainedBytes: r.Response.RetainedBytes, Binary: r.Response.Binary,
		Truncated: r.Response.Truncated, BodyWithheld: r.Response.BodyWithheld, Method: r.Request.Method,
		Route: route, Status: r.Response.Status, StartedAt: r.StartedAt}
}

// CompareRuns reads both records under the history lock. Nil rules selects the
// case's saved rules; supplied rules replace them for this comparison only.
func CompareRuns(root, beforeID, afterID string, rules *IgnoreRules) (result Comparison, err error) {
	return compareRuns(root, beforeID, afterID, rules, true)
}

// CompareHistoryRuns also compares independent requests. Saved comparison
// rules apply when both runs belong to the same saved request.
func CompareHistoryRuns(root, beforeID, afterID string) (Comparison, error) {
	return compareRuns(root, beforeID, afterID, nil, false)
}

func compareRuns(root, beforeID, afterID string, rules *IgnoreRules, requireCase bool) (result Comparison, err error) {
	result.Differences = []Difference{}
	result.Limitations = []string{}
	err = historyDB(root, func(db *sql.DB) error {
		read := func(id string) (Run, error) {
			r, e := scanRun(db.QueryRow("SELECT id,case_id,pinned,evidence FROM runs WHERE id=?", id))
			if e == sql.ErrNoRows {
				return r, Fail("not_found", "comparison run is missing or evicted")
			}
			return r, e
		}
		a, e := read(beforeID)
		if e != nil {
			return e
		}
		b, e := read(afterID)
		if e != nil {
			return e
		}
		sameCase := a.CaseID != "" && a.CaseID == b.CaseID
		if requireCase && !sameCase {
			return Fail("invalid_input", "comparison requires two runs of the same saved case")
		}
		if a.Scenario != nil || b.Scenario != nil {
			return Fail("invalid_input", "compare individual request runs instead of scenario reports")
		}
		if rules != nil {
			result.Ignore = *rules
		} else if sameCase {
			items, e := cases(root)
			if e != nil {
				return e
			}
			for _, c := range items {
				if c.ID == a.CaseID {
					result.Ignore = c.ComparisonIgnore
					break
				}
			}
		}
		if e := result.Ignore.Validate(); e != nil {
			return e
		}
		if sameCase {
			result.CaseID = a.CaseID
		}
		result.Before = identity(a)
		result.After = identity(b)
		result.compare(a, b)
		return nil
	})
	return
}
func comparisonClip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "�") + "…"
}
func (c *Comparison) limitation(s string) {
	for _, v := range c.Limitations {
		if s == v {
			return
		}
	}
	c.Limitations = append(c.Limitations, s)
}
func (c *Comparison) add(area, path, kind string, a, b any) {
	if len(c.Differences) >= 100 {
		c.limitation("Output limited to 100 differences")
		return
	}
	bound := func(v any) any {
		raw, _ := json.Marshal(v)
		if len(raw) > 1024 {
			c.limitation("Difference values limited to 1024 bytes; previews may be incomplete")
			return comparisonClip(string(raw), 1024)
		}
		return v
	}
	if len(path) > 1024 {
		c.limitation("Difference paths limited to 1024 bytes")
	}
	c.Differences = append(c.Differences, Difference{area, comparisonClip(path, 1024), kind, bound(a), bound(b)})
}
func (c *Comparison) compare(a, b Run) {
	for _, v := range []struct{ path, a, b string }{{"environment", a.Environment, b.Environment}, {"contractDigest", a.ContractDigest, b.ContractDigest}, {"inputDigest", a.InputDigest, b.InputDigest}} {
		if v.a != v.b {
			c.add("context", v.path, "changed", v.a, v.b)
		}
	}
	if a.Response.Status != b.Response.Status {
		c.add("status", "", "changed", a.Response.Status, b.Response.Status)
	}
	headers := func(h http.Header) map[string]any {
		out := map[string]any{}
		keys := []string{}
		for k := range h {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			key := strings.ToLower(k)
			old, _ := out[key].([]string)
			out[key] = append(old, h[k]...)
		}
		for _, k := range c.Ignore.Headers {
			delete(out, strings.ToLower(k))
		}
		return out
	}
	ah, bh := headers(a.Response.Headers), headers(b.Response.Headers)
	ignored := jsonIgnore{pointers: make(map[string]bool)}
	for _, pointer := range c.Ignore.JSONPointers {
		ignored.pointers[pointer] = true
	}
	for _, path := range c.Ignore.JSONPaths {
		steps, _ := parseJSONPath(path)
		ignored.paths = append(ignored.paths, steps)
	}
	for _, k := range comparisonKeys(ah, bh) {
		x, xok := ah[k]
		y, yok := bh[k]
		if !reflect.DeepEqual(x, y) {
			c.add("header", k, differenceKind(xok, yok), x, y)
		}
	}
	for _, v := range []struct {
		label   string
		x       Exchange
		headers map[string]any
	}{{"Before", a.Response, ah}, {"After", b.Response, bh}} {
		if v.x.Status == 0 {
			c.limitation(v.label + " response unavailable")
		}
		if v.x.Binary {
			c.limitation(v.label + " body is binary; only retained metadata can be compared")
		}
		if v.x.BodyWithheld {
			c.limitation(v.label + " body was withheld")
		}
		if v.x.Truncated {
			c.limitation(v.label + " body was truncated")
		}
		raw, _ := json.Marshal(v.headers)
		bodyRedacted := maskedRunValue(v.x.Body)
		if bodyRedacted && (len(ignored.pointers) > 0 || len(ignored.paths) > 0) {
			if body, err := jsonValue(v.x.Body); err == nil {
				bodyRedacted = ignored.visibleRedaction(body, "", nil)
			}
		}
		if bodyRedacted || maskedRunValue(string(raw)) {
			c.limitation(v.label + " evidence is redacted; hidden values cannot be compared")
		}
	}
	x, y := a.Response, b.Response
	if x.Binary || y.Binary || x.BodyWithheld || y.BodyWithheld || x.Status == 0 || y.Status == 0 {
		c.BodyFormat = "unavailable"
		for _, v := range []struct {
			p    string
			a, b any
		}{{"retainedBytes", x.RetainedBytes, y.RetainedBytes}, {"binary", x.Binary, y.Binary}, {"truncated", x.Truncated, y.Truncated}, {"bodyWithheld", x.BodyWithheld, y.BodyWithheld}} {
			if !reflect.DeepEqual(v.a, v.b) {
				c.add("body-metadata", v.p, "changed", v.a, v.b)
			}
		}
		return
	}
	av, ae := jsonValue(x.Body)
	bv, be := jsonValue(y.Body)
	if ae == nil && be == nil {
		c.BodyFormat = "json"
		c.jsonDiff("", av, true, bv, true, nil, ignored)
		return
	}
	c.BodyFormat = "text"
	// A linear line diff keeps the common prefix and suffix as context. The
	// changed middle is a replacement hunk, avoiding quadratic LCS memory.
	if x.Body == y.Body {
		return
	}
	al, bl := strings.Split(x.Body, "\n"), strings.Split(y.Body, "\n")
	start := 0
	for start < len(al) && start < len(bl) && al[start] == bl[start] {
		start++
	}
	endA, endB := len(al), len(bl)
	for endA > start && endB > start && al[endA-1] == bl[endB-1] {
		endA--
		endB--
	}
	remaining := 100 - len(c.Differences)
	for i := start; i < endA && len(c.Differences) < 100; i++ {
		c.add("text", "/"+strconv.Itoa(i+1), "removed", al[i], nil)
	}
	for i := start; i < endB && len(c.Differences) < 100; i++ {
		c.add("text", "/"+strconv.Itoa(i+1), "added", nil, bl[i])
	}
	if endA+endB-2*start > remaining {
		c.limitation("Output limited to 100 differences")
	}
}
func differenceKind(a, b bool) string {
	if !a {
		return "added"
	}
	if !b {
		return "removed"
	}
	return "changed"
}
func comparisonKeys(a, b map[string]any) []string {
	keys := map[string]bool{}
	for k := range a {
		keys[k] = true
	}
	for k := range b {
		keys[k] = true
	}
	out := []string{}
	for k := range keys {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

type jsonIgnore struct {
	pointers map[string]bool
	paths    [][]pathStep
}

func (r jsonIgnore) matches(pointer string, steps []pathStep) bool {
	if r.pointers[pointer] {
		return true
	}
	for _, path := range r.paths {
		if len(path) != len(steps) {
			continue
		}
		match := true
		for i, step := range path {
			if step.kind != '*' && step != steps[i] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func (r jsonIgnore) visibleRedaction(value any, path string, steps []pathStep) bool {
	if r.matches(path, steps) {
		return false
	}
	if len(steps) > 64 {
		// The diff reports this depth as a limitation as well.
		return true
	}
	switch x := value.(type) {
	case string:
		return maskedRunValue(x)
	case map[string]any:
		for key, child := range x {
			if maskedRunValue(key) || r.visibleRedaction(child, path+"/"+pointerToken(key), append(steps, pathStep{kind: '.', key: key})) {
				return true
			}
		}
	case []any:
		for i, child := range x {
			if r.visibleRedaction(child, path+"/"+strconv.Itoa(i), append(steps, pathStep{kind: '[', index: i})) {
				return true
			}
		}
	}
	return false
}

func (c *Comparison) jsonDiff(path string, a any, aok bool, b any, bok bool, steps []pathStep, ignored jsonIgnore) {
	if ignored.matches(path, steps) {
		return
	}
	if len(c.Differences) >= 100 {
		c.limitation("Output limited to 100 differences")
		return
	}
	if len(steps) > 64 {
		c.limitation("JSON comparison depth limited to 64")
		return
	}
	am, amok := a.(map[string]any)
	bm, bmok := b.(map[string]any)
	if (amok || !aok) && (bmok || !bok) && (len(am) > 0 || len(bm) > 0) {
		for _, k := range comparisonKeys(am, bm) {
			av, ao := am[k]
			bv, bo := bm[k]
			c.jsonDiff(path+"/"+pointerToken(k), av, ao, bv, bo, append(steps, pathStep{kind: '.', key: k}), ignored)
		}
		return
	}
	aa, aaok := a.([]any)
	ba, baok := b.([]any)
	if (aaok || !aok) && (baok || !bok) && (len(aa) > 0 || len(ba) > 0) {
		for i := 0; i < max(len(aa), len(ba)); i++ {
			var av, bv any
			ao, bo := i < len(aa), i < len(ba)
			if ao {
				av = aa[i]
			}
			if bo {
				bv = ba[i]
			}
			c.jsonDiff(path+"/"+strconv.Itoa(i), av, ao, bv, bo, append(steps, pathStep{kind: '[', index: i}), ignored)
		}
		return
	}
	if aok != bok || !typedEqual(a, b) {
		c.add("json", path, differenceKind(aok, bok), a, b)
	}
}

func ComparisonIgnoreSchema() map[string]any {
	array := func() map[string]any {
		return map[string]any{"type": "array", "maxItems": 100, "items": map[string]any{"type": "string"}}
	}
	return map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{"jsonPointers": array(), "jsonPaths": array(), "headers": array()}}
}
