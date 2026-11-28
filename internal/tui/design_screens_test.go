package tui

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

// petstore builds the project the design's reference screens show:
// petstore-api with staging selected and three tags of endpoints.
func petstore(t testing.TB) *Model {
	t.Helper()
	k, err := newKeymap(KeyConfig{})
	if err != nil {
		t.Fatal(err)
	}
	m := &Model{root: "/work/petstore-api", credentials: project.NewCredentials(nil), keys: k, width: 120, height: 36, drafts: map[string]*draft{},
		now: func() time.Time { return designNow }}
	m.data.snapshot.Manifest.Name = "petstore-api"
	m.data.snapshot.Environments = []project.Resource{
		{Environment: project.Environment{ID: "env-local", Name: "local", Classification: "nonproduction", BaseURLs: map[string]string{"pets": "http://localhost:8080"}}},
		{Environment: project.Environment{ID: "env-staging", Name: "staging", Classification: "nonproduction", BaseURLs: map[string]string{"pets": "https://staging.petstore.io/v2"}}},
		{Environment: project.Environment{ID: "env-production", Name: "production", Classification: "production", BaseURLs: map[string]string{"pets": "https://api.petstore.io/v2"}}},
	}
	m.data.activeEnv = "env-staging"
	spec := project.Specification{ID: "source", ModuleID: "pets", Location: "specs/petstore.yaml", Base: map[string]any{"info": map[string]any{"title": "petstore", "version": "2.0.1"}}}
	op := func(tag, summary string, extra map[string]any) map[string]any {
		o := map[string]any{"summary": summary, "tags": []any{tag}, "responses": map[string]any{"200": map[string]any{"description": "OK"}}}
		for k, v := range extra {
			o[k] = v
		}
		return o
	}
	add := func(method, path string, o map[string]any) {
		spec.Endpoints = append(spec.Endpoints, project.Endpoint{ID: method + " " + path, SourceID: "source", ModuleID: "pets", Method: method, Path: path, Operation: o})
	}
	add("GET", "/pets", op("pets", "List pets", map[string]any{
		"description": "Returns pets the store holds, newest first.",
		"parameters": []any{
			map[string]any{"name": "limit", "in": "query", "schema": map[string]any{"type": "integer", "default": 20}},
			map[string]any{"name": "status", "in": "query", "schema": map[string]any{"type": "string", "enum": []any{"available", "pending", "sold"}}},
		},
		"responses": map[string]any{
			"200": map[string]any{"description": "Pet[]"},
			"400": map[string]any{"description": "Invalid status value"},
		},
	}))
	add("POST", "/pets", op("pets", "Add a pet", nil))
	petID := []any{map[string]any{"name": "petId", "in": "path", "required": true, "schema": map[string]any{"type": "integer"}}}
	add("GET", "/pets/{petId}", op("pets", "Find pet by ID", map[string]any{"parameters": petID}))
	add("PUT", "/pets/{petId}", op("pets", "Update a pet", map[string]any{"parameters": petID}))
	add("DELETE", "/pets/{petId}", op("pets", "Delete a pet", map[string]any{"parameters": petID}))
	add("GET", "/store/inventory", op("store", "Inventory by status", nil))
	add("POST", "/store/orders", op("store", "Place an order", nil))
	add("GET", "/store/orders/{orderId}", op("store", "Find an order", nil))
	add("POST", "/user", op("user", "Create a user", nil))
	add("GET", "/user/login", op("user", "Log in", nil))
	add("GET", "/user/{username}", op("user", "Get a user", nil))
	m.data.specs = []project.Specification{spec}
	m.data.specGen++
	saved := func(id, name, endpoint string) project.CaseResource {
		c := project.CaseResource{}
		c.ID, c.Name = id, name
		c.Request = project.RequestDraft{EndpointID: endpoint, Module: "pets"}
		return c
	}
	m.data.cases = []project.CaseResource{
		saved("c1", "Available pets only", "GET /pets"),
		saved("c2", "Newest 5", "GET /pets"),
		saved("c3", "Order with two pets", "POST /store/orders"),
	}
	m.data.caseGen++
	m.indexModules()
	m.clampLists()
	return m
}

var designNow = time.Date(2026, 11, 28, 12, 40, 0, 0, time.Local)

// petDraft opens GET /pets/{petId} with petId 42 and the given optional
// inputs, sending a login from the keychain, as R13 and G1 show it.
func petDraft(m *Model, optional ...any) *draft {
	for i := range m.data.specs[0].Endpoints {
		e := &m.data.specs[0].Endpoints[i]
		if e.ID == "GET /pets/{petId}" {
			e.Operation["parameters"] = append([]any{
				map[string]any{"name": "petId", "in": "path", "required": true, "schema": map[string]any{"type": "integer"}},
				map[string]any{"name": "Accept", "in": "header", "schema": map[string]any{"type": "string", "default": "application/json"}},
			}, optional...)
			m.openEndpoint(project.EndpointMatch{Endpoint: *e})
		}
	}
	m.req.request.Path["petId"] = "42"
	m.req.request.Headers = []project.RequestField{{Name: "Authorization", Value: "{{secret:login}}"}}
	return m.req
}

var (
	includeOwner = map[string]any{"name": "include", "in": "query", "schema": map[string]any{"type": "string", "example": "owner"}}
	requestID    = map[string]any{"name": "X-Request-Id", "in": "header", "schema": map[string]any{"type": "string", "format": "uuid"}}
	expandOwner  = map[string]any{"name": "expand", "in": "query", "schema": map[string]any{"type": "string", "example": "owner"}}
)

// changed copies an endpoint of src with the change I11 names: a required
// limit on GET /pets, a tag field in the PUT body.
func changed(src *project.Specification, id string) project.Endpoint {
	for _, e := range src.Endpoints {
		if e.ID != id {
			continue
		}
		op := map[string]any{}
		for k, v := range e.Operation {
			op[k] = v
		}
		if e.Method == "GET" {
			op["parameters"] = []any{
				map[string]any{"name": "limit", "in": "query", "required": true, "schema": map[string]any{"type": "integer", "default": 20}},
				map[string]any{"name": "status", "in": "query", "schema": map[string]any{"type": "string", "enum": []any{"available", "pending", "sold"}}},
			}
		} else {
			op["requestBody"] = map[string]any{"content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"properties": map[string]any{"tag": map[string]any{"type": "string"}}}}}}
		}
		e.Operation = op
		return e
	}
	panic(id)
}

// designScreens builds each reference screen of 03 Screens › 15.
var designScreens = map[string]func(m *Model){
	"E1": func(m *Model) {},
	"R13": func(m *Model) {
		d := petDraft(m, includeOwner, requestID)
		d.exchange = &project.Exchange{Method: "GET", Destination: "https://staging.petstore.io/v2/pets/42", Status: 500, DurationMS: 212,
			Body: "{\"code\":\"E_DB\",\"message\":\"database unavailable\"}", RetainedBytes: 61,
			Contract: &project.ContractResult{Documented: true, Description: "Unexpected error", Checks: []project.ContractCheck{
				{Name: "status", Outcome: "passed"}, {Name: "content type", Outcome: "passed"},
				{Name: "body", Outcome: "failed", Mismatches: []project.ContractMismatch{{Field: "body.code", Expected: "integer", Actual: "string \"E_DB\""}}},
			}}}
		d.view = describeBody(*d.exchange)
		m.respFocus = true
		text, kind := responseFlash(*d.exchange, false)
		m.flash = flash{text: text, kind: kind, expires: designNow.Add(time.Hour)}
	},
	"G1": func(m *Model) {
		m.data.activeEnv = "env-production"
		d := petDraft(m, expandOwner)
		m.confirmProduction(d, d.request, project.PreparedRequest{Method: "GET", URL: "https://api.petstore.io/v2/pets/42"})
	},
	"H1": func(m *Model) {
		now := designNow
		run := func(id, method, route, env string, status int, ago time.Duration, pinned bool) project.Run {
			outcome := "passed"
			if status >= 400 {
				outcome = "failed"
			}
			return project.Run{ID: id, Environment: env, Route: route, StartedAt: now.Add(-ago), Outcome: outcome, Pinned: pinned,
				Request: project.Exchange{Method: method}, Response: project.Exchange{Status: status}}
		}
		m.history = []project.Run{
			run("r1", "POST", "/pets", "env-staging", 201, 22*time.Hour+38*time.Minute, true),
			run("r2", "GET", "/pets/{petId}", "env-staging", 200, 2*time.Minute, false),
			run("r3", "GET", "/store/orders/{orderId}", "env-staging", 404, time.Hour, false),
			run("r4", "GET", "/pets/findByStatus", "env-local", 200, 3*time.Hour, false),
			run("r5", "POST", "/user/login", "env-production", 401, 20*time.Hour, false),
			run("r6", "GET", "/pets/{petId}", "env-staging", 200, 27*time.Hour+28*time.Minute, false),
		}
		history := m.history
		m.goToPlace(historyPlace)
		m.history, m.flash = history, flash{}
		m.lists[historyPlace].cursor = 3
		m.clampLists()
	},
	"I11": func(m *Model) {
		src := &m.data.specs[0]
		src.Mode, src.Location = "url", "https://petstore.io/specs/petstore.yaml"
		f := &importFlow{dir: m.root, location: src.Location, source: src}
		m.importing = f
		src.Endpoints = append(src.Endpoints, project.Endpoint{ID: "DELETE /stores/{storeId}", Method: "DELETE", Path: "/stores/{storeId}"})
		gone := project.CaseResource{}
		gone.ID, gone.Name, gone.Request.EndpointID = "c4", "Close a store", "DELETE /stores/{storeId}"
		more := gone
		more.ID, more.Name, more.Request.EndpointID = "c5", "Find pet 42", "GET /pets/{petId}"
		m.data.cases = append(m.data.cases, gone, more)
		step := func(id string) project.ScenarioResource {
			s := project.ScenarioResource{}
			s.ID, s.Steps = id, []project.ScenarioStep{{ID: "one", CaseID: "c1"}}
			return s
		}
		m.data.scenarios = []project.ScenarioResource{step("s1"), step("s2")}
		ep := func(method, path string, op map[string]any) project.Endpoint {
			return project.Endpoint{ID: method + " " + path, Method: method, Path: path, Operation: op}
		}
		f.previewRefresh(m, project.RefreshPreview{IncomingVersion: "2.1.0",
			Added:   []project.Endpoint{ep("POST", "/pets/{petId}/photos", nil), ep("GET", "/pets/{petId}/photos", nil)},
			Removed: []project.Endpoint{ep("DELETE", "/stores/{storeId}", nil)},
			Cases:   []project.CaseResource{gone},
			Changed: []project.Endpoint{changed(src, "GET /pets"), changed(src, "PUT /pets/{petId}")},
		}, nil)
	},
}

// designScreen builds name at the reference size, 120 × 36.
func designScreen(t *testing.T, name string) string {
	t.Helper()
	m := petstore(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	designScreens[name](m)
	return m.View().Content
}

var designNames = []string{"E1", "R13", "G1", "H1", "I11"}

// TestDesignScreensMatchTheirFrames holds E1, R13, G1, H1 and I11 to the
// layout, glyphs and words of their frames in 03 Screens › 15, as reviewed
// against the design. DESIGN_ANSI=dir also writes each screen with its
// styling, to show in a real terminal at 120 × 36.
func TestDesignScreensMatchTheirFrames(t *testing.T) {
	useTheme(t, terminalTheme(), display{})
	for _, name := range designNames {
		t.Run(name, func(t *testing.T) {
			view := designScreen(t, name)
			if dir := os.Getenv("DESIGN_ANSI"); dir != "" {
				if err := os.WriteFile(filepath.Join(dir, name+".ansi"), []byte(view), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got := ansi.Strip(view) + "\n"
			lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
			if len(lines) != 36 {
				t.Fatalf("%d rows, want 36", len(lines))
			}
			for i, line := range lines {
				if w := ansi.StringWidth(line); w != 120 {
					t.Fatalf("row %d is %d cells wide, want 120: %q", i, w, line)
				}
			}
			path := filepath.Join("testdata", "design", name+".golden")
			if os.Getenv("UPDATE_GOLDEN") == "1" {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Fatalf("%s no longer matches its frame; compare it with the design, then rerun with UPDATE_GOLDEN=1:\n%s", name, got)
			}
		})
	}
}

// TestDesignScreensInEveryThemeMode draws each reference screen in the four
// modes of 03 Screens › 15: the terminal's palette (dark and light are the
// terminal's own, so the output is the same), a custom theme and NO_COLOR.
// Layout never changes with the mode; colour does, and state always reads
// from a glyph and a word.
func TestDesignScreensInEveryThemeMode(t *testing.T) {
	custom, err := loadTheme(writeTheme(t, lime), display{ansi256: true})
	if err != nil {
		t.Fatal(err)
	}
	words := map[string][]string{
		"E1":  {"› ", "GET", "● staging"},
		"R13": {"✕ 500 Internal Server Error", "✕ 1 mismatch"},
		"G1":  {"▲ PRODUCTION", "▲ Send this request to production?", "y send to production"},
		"H1":  {"✓ 201", "✕ 404", "› "},
		"I11": {"+ 2 added", "− 1 removed", "~ 2 changed", "ℹ Saved inputs are kept", "› Keep the current spec"},
	}
	for _, name := range designNames {
		useTheme(t, terminalTheme(), display{})
		layout := ansi.Strip(designScreen(t, name))
		modes := []struct {
			mode  string
			theme Theme
			d     display
			check func(t *testing.T, view string)
		}{
			{"terminal", terminalTheme(), display{}, func(t *testing.T, view string) {
				if trueColour.MatchString(view) || strings.Contains(view, "38;5;") {
					t.Fatal("the terminal palette uses the 16 ANSI slots only")
				}
				for _, p := range sgrParams(view) {
					if regexp.MustCompile("(^|;)4[0-79](;|$)").MatchString(p) {
						t.Fatalf("tinted fill %q: fills are reverse video", p)
					}
				}
			}},
			{"custom", custom, display{ansi256: true}, func(t *testing.T, view string) {
				if trueColour.MatchString(view) {
					t.Fatal("truecolour is never assumed")
				}
				if colour := regexp.MustCompile("38;5;[0-9]+").FindString(accent.Render("x")); colour == "" || !strings.Contains(view, colour) {
					t.Fatalf("the custom accent %q does not reach the screen", colour)
				}
			}},
			{"NO_COLOR", custom, display{noColor: true, ansi256: true}, func(t *testing.T, view string) {
				for _, p := range sgrParams(view) {
					if colourSGR.MatchString(p) || strings.Contains(p, "38") || strings.Contains(p, "48") {
						t.Fatalf("colour SGR %q under NO_COLOR", p)
					}
				}
			}},
		}
		for _, mode := range modes {
			t.Run(name+"/"+mode.mode, func(t *testing.T) {
				useTheme(t, mode.theme, mode.d)
				view := designScreen(t, name)
				if got := ansi.Strip(view); got != layout {
					t.Fatalf("the %s mode changes the layout:\n%s", mode.mode, got)
				}
				mode.check(t, view)
				for _, w := range words[name] {
					if !strings.Contains(layout, w) {
						t.Fatalf("%s lacks %q", name, w)
					}
				}
				// Fills are reverse video in every mode: the selection, the
				// status badge and the environment chip.
				if !strings.Contains(view, "\x1b[7") && !regexp.MustCompile("\x1b\\[[0-9;]*;7[;m]").MatchString(view) {
					t.Fatal("no reverse video fill")
				}
			})
		}
	}
}
