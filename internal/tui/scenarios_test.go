package tui_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/google/uuid"
	"github.com/nikhil-sharma-b/reqscope/internal/cli"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
	"github.com/nikhil-sharma-b/reqscope/internal/tui"
)

func scenarioWorkspace(t *testing.T, url, envName string) (string, project.CaseResource) {
	t.Helper()
	root := workspace(t, url, envName, true)
	c := saveCase(t, root, "Case", project.RequestDraft{Module: "api", Method: "GET", URL: "/?q={{value}}", Variables: map[string]string{"value": "ordinary"}})
	return root, c
}

func TestScenarioAuthorCheckRunEditDeleteAndCLIParity(t *testing.T) {
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"from-response"}`)
	}))
	defer server.Close()
	root, c := scenarioWorkspace(t, server.URL, "staging")
	s, err := project.SaveScenario(root, project.Scenario{ID: uuid.NewString(), Name: "Workflow", Steps: []project.ScenarioStep{
		{ID: "first", CaseID: c.ID, Overrides: map[string]string{"value": "step"}, Extracts: map[string]string{"id": "/id"}},
		{ID: "second", CaseID: c.ID, Bindings: map[string]project.ScenarioBinding{"value": {StepID: "first", Extract: "id"}}},
	}}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	id := s.ID
	m := newModel(t, root, 160, 50)
	press(m, "3")
	wantScreen(t, m, "Workflow", "2 steps")
	press(m, ":")
	moveTo(t, m, "Check")
	press(m, "enter")
	wantScreen(t, m, "Workflow is ready to run")
	press(m, "esc", "s")
	if len(requests) != 2 || requests[0] != "/?q=step" || requests[1] != "/?q=from-response" {
		t.Fatalf("%v", requests)
	}
	wantScreen(t, m, "Workflow passed", "2 steps", "200 · ")
	press(m, "esc")
	review, _ := project.ReviewAccess(root, "staging")
	project.ApproveAccess(root, review)
	var out, diag bytes.Buffer
	if code := cli.Run([]string{"scenario", "run", id, "--project", root, "--env", "staging", "--output", "json"}, strings.NewReader(""), &out, &diag); code != 0 || len(requests) != 4 || requests[2] != requests[0] || requests[3] != requests[1] {
		t.Fatalf("%d %s %v", code, &out, requests)
	}
	// Editing the steps keeps a binding made by hand under another name.
	press(m, "enter")
	wantScreen(t, m, "uses  value")
	if saved, _ := project.GetScenario(root, id); saved.Steps[1].Bindings["value"].Extract != "id" {
		t.Fatalf("%+v", saved.Steps)
	}
	press(m, ":")
	moveTo(t, m, "Delete…")
	press(m, "enter")
	wantScreen(t, m, "Delete “Workflow”?")
	press(m, "down", "enter")
	if _, err := project.GetScenario(root, id); err == nil {
		t.Fatal("not deleted")
	}
}

func productionScenario(t *testing.T, handler http.HandlerFunc, continueOnFailure bool) (string, *tui.Model) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	root, c := scenarioWorkspace(t, server.URL, "production")
	s := project.Scenario{ID: uuid.NewString(), Name: "Production", ContinueOnFailure: continueOnFailure, Steps: []project.ScenarioStep{{ID: "one", CaseID: c.ID}, {ID: "two", CaseID: c.ID}}}
	if _, err := project.SaveScenario(root, s, "", false); err != nil {
		t.Fatal(err)
	}
	m := newModel(t, root, 160, 50)
	// Production is never reselected on reopen; choose it explicitly.
	press(m, "e")
	moveTo(t, m, "production")
	press(m, "enter", "3")
	return root, m
}

func TestScenarioAsksBeforeEveryProductionSend(t *testing.T) {
	var calls atomic.Int32
	_, m := productionScenario(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); io.WriteString(w, `{}`) }, true)
	press(m, "s")
	wantScreen(t, m, "Send this request to production?", "only reads data")
	if calls.Load() != 0 {
		t.Fatal("sent before confirmation")
	}
	press(m, "y")
	if calls.Load() != 1 {
		t.Fatalf("calls=%d", calls.Load())
	}
	wantScreen(t, m, "Send this request to production?")
	press(m, "esc")
	if calls.Load() != 1 {
		t.Fatal("cancelling sent the next step")
	}
	wantScreen(t, m, "Production cancelled", "1 sent · 1 not sent", "not sent")
	press(m, "esc", "s", "y", "y")
	if calls.Load() != 3 {
		t.Fatalf("calls=%d", calls.Load())
	}
	wantScreen(t, m, "Production passed")
}

func TestScenarioCancelsActiveTransport(t *testing.T) {
	started := make(chan struct{})
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); close(started); <-r.Context().Done() }))
	defer server.Close()
	root, c := scenarioWorkspace(t, server.URL, "staging")
	project.SaveScenario(root, project.Scenario{ID: uuid.NewString(), Name: "Wait", Steps: []project.ScenarioStep{{ID: "one", CaseID: c.ID}, {ID: "two", CaseID: c.ID}}}, "", false)
	m := newModel(t, root)
	press(m, "3")
	// The first event says step 1 is sending; the next waits on the transport.
	_, next := m.Update(send(m, "s")())
	wantScreen(t, m, "Running Wait", "step 1 of 2", "sending…", "waiting", "esc stops after the current step")
	done := make(chan tea.Msg, 1)
	go func() { done <- next() }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("transport never started")
	}
	if send(m, "n") != nil {
		t.Fatal("started editing during a run")
	}
	// esc stops after the current step; a second esc stops it now.
	press(m, "esc")
	wantScreen(t, m, "Stopping after the current step", "esc again stops now")
	select {
	case <-done:
		t.Fatal("the first esc cut the current step short")
	case <-time.After(50 * time.Millisecond):
	}
	press(m, "esc")
	select {
	case msg := <-done:
		run(m, func() tea.Msg { return msg })
	case <-time.After(3 * time.Second):
		t.Fatal("cancelling did not stop the transport")
	}
	if calls.Load() != 1 {
		t.Fatalf("calls=%d", calls.Load())
	}
	wantScreen(t, m, "Wait cancelled", "not sent")
}

func TestScenarioAsksBeforeFollowingAProductionRedirect(t *testing.T) {
	var calls atomic.Int32
	_, m := productionScenario(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/redirected?token=sensitive", http.StatusFound)
			return
		}
		io.WriteString(w, `{}`)
	}, false)
	press(m, "s", "y")
	if calls.Load() != 1 {
		t.Fatalf("calls=%d", calls.Load())
	}
	wantScreen(t, m, "Send this request to production?", "/redirected")
	rejectScreen(t, m, "token=")
	press(m, "esc")
	if calls.Load() != 1 {
		t.Fatal("cancelled redirect was followed")
	}
	wantScreen(t, m, "scenario cancelled")
}

func TestScenarioLoginApprovalForTheCLI(t *testing.T) {
	const token = "tui-approved-fresh-session"
	var authenticated atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/me" {
			authenticated.Store(r.Header.Get("Authorization") == "Bearer "+token)
		}
		io.WriteString(w, `{"custom":"`+token+`","echo":"`+token+`"}`)
	}))
	defer server.Close()
	root, login := scenarioWorkspace(t, server.URL, "staging")
	login.Request.URL = "/login"
	login, err := project.SaveCase(root, login.Case, login.Revision, false)
	if err != nil {
		t.Fatal(err)
	}
	consumer := saveCase(t, root, "Authenticated", project.RequestDraft{Module: "api", Method: "GET", URL: "/me", Headers: []project.RequestField{{Name: "Authorization", Value: "{{auth}}"}}})
	s, err := project.SaveScenario(root, project.Scenario{ID: uuid.NewString(), Name: "Login", Steps: []project.ScenarioStep{
		{ID: "login", CaseID: login.ID, SecretExtracts: map[string]project.SecretExtraction{"session": {Pointer: "/custom", Destinations: []project.CredentialBinding{{Kind: "bearer", Module: "api", Destination: server.URL + "/me", In: "header", Field: "Authorization"}}}}},
		{ID: "me", CaseID: consumer.ID, Bindings: map[string]project.ScenarioBinding{"auth": {StepID: "login", Extract: "session"}}},
	}}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	access, _ := project.ReviewAccess(root, "staging")
	project.ApproveAccess(root, access)
	runCLI := func(expected int) {
		t.Helper()
		var out, diag bytes.Buffer
		code := cli.Run([]string{"scenario", "run", s.ID, "--project", root, "--env", "staging", "--output", "json"}, strings.NewReader(""), &out, &diag)
		if code != expected || strings.Contains(out.String()+diag.String(), token) {
			t.Fatalf("code %d: %s %s", code, &out, &diag)
		}
	}
	runCLI(4)
	m := newModel(t, root, 160, 50)
	approve := func() {
		press(m, ":")
		moveTo(t, m, "Check")
		press(m, "enter")
		wantScreen(t, m, "Step 1 logs in to", "needs approval")
		moveTo(t, m, "Approve step 1…")
		press(m, "enter")
	}
	press(m, "3")
	approve()
	wantScreen(t, m, "Step 1 logs in to staging", "Step 1 · GET /login · Case", "Credential", "••••••••", "/custom", "Destination", server.URL+"/me", strings.TrimPrefix(server.URL, "http://")+". Nothing is sent", "until you choose")
	if !selected(m, "Cancel, don't approve") {
		t.Fatal("cancel is not selected first")
	}
	press(m, "y", "enter")
	runCLI(4)
	approve()
	moveTo(t, m, "Approve step 1 for this scenario")
	press(m, "enter")
	runCLI(0)
	if !authenticated.Load() {
		t.Fatal("the CLI did not attach the approved token")
	}
	press(m, "s")
	wantScreen(t, m, "Passed")
	rejectScreen(t, m, token)
}

func TestSharedRequestNamesItsScenariosBeforeSaving(t *testing.T) {
	root, c := scenarioWorkspace(t, "http://localhost:12345", "staging")
	if _, err := project.SaveScenario(root, project.Scenario{ID: uuid.NewString(), Name: "Affected", Steps: []project.ScenarioStep{{ID: "one", CaseID: c.ID}}}, "", false); err != nil {
		t.Fatal(err)
	}
	m := newModel(t, root, 160, 50)
	wantScreen(t, m, "Used by", "Affected")
	press(m, "enter", "enter", "ctrl+u")
	typeText(m, "/changed")
	press(m, "enter", "ctrl+s")
	wantScreen(t, m, "Change a shared request?", "Affected")
	if !selected(m, "Keep editing") {
		t.Fatal("saving is selected first")
	}
	press(m, "y", "enter")
	if before, _ := project.GetCase(root, c.ID); before.Request.URL == "/changed" {
		t.Fatal("saved before confirming")
	}
	press(m, "ctrl+s", "down", "enter")
	if after, _ := project.GetCase(root, c.ID); after.Request.URL != "/changed" {
		t.Fatal("confirmed save did not write")
	}
}

func TestHistoryPinViewAndCompare(t *testing.T) {
	root := workspace(t, "http://127.0.0.1:1", "staging", false)
	c, err := project.SaveCase(root, project.Case{ID: uuid.NewString(), Name: "comparison", ComparisonIgnore: project.IgnoreRules{JSONPointers: []string{"/ignored"}, Headers: []string{"Date"}}, Request: project.RequestDraft{Module: "api", Method: "GET", URL: "/"}}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := project.SendCase(context.Background(), root, "local", c.ID, nil, project.SendOptions{})
	b, _ := project.SendCase(context.Background(), root, "staging", c.ID, nil, project.SendOptions{})
	m := newModel(t, root, 160, 50)
	press(m, "2")
	wantScreen(t, m, "History 2", "✕ ---")
	press(m, ":", "down", "enter")
	wantScreen(t, m, "Pinned", "Recent")
	run, _ := project.GetRun(root, b.RunID)
	if !run.Pinned {
		t.Fatal("not pinned")
	}
	press(m, "enter")
	wantScreen(t, m, "Request", "failed")
	press(m, "esc", "space", "j", "space")
	wantScreen(t, m, "◆", "2 marked. Enter compares them.")
	press(m, "enter")
	wantScreen(t, m, "Compare", "Before", "After")
	press(m, "esc", "esc")
	press(m, ":")
	typeText(m, "compare two runs by id")
	press(m, "enter", "ctrl+u")
	typeText(m, a.RunID+" missing")
	press(m, "enter")
	wantScreen(t, m, "missing or evicted")
	press(m, "ctrl+u")
	typeText(m, a.RunID+" "+b.RunID)
	press(m, "enter")
	wantScreen(t, m, "Compare")
	for i := 0; i < 25; i++ {
		press(m, "j")
	}
	view := screen(m)
	if !strings.Contains(view, "/ignored") && !strings.Contains(view, "unavailable") {
		t.Fatal(view)
	}
}

func TestScenarioReportReopensFromHistory(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{}`) }))
	defer server.Close()
	root, c := scenarioWorkspace(t, server.URL, "staging")
	s, err := project.SaveScenario(root, project.Scenario{ID: uuid.NewString(), Name: "Workflow", Steps: []project.ScenarioStep{{ID: "one", CaseID: c.ID}}}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := project.RunScenario(context.Background(), root, "staging", s.ID, project.ScenarioOptions{}); err != nil {
		t.Fatal(err)
	}
	m := newModel(t, root)
	press(m, "2")
	wantScreen(t, m, "scenario", "Workflow")
	press(m, "enter")
	wantScreen(t, m, "Passed", "one", "passed")
}

func TestCtrlCDuringAProductionPromptStopsTheScenario(t *testing.T) {
	var calls atomic.Int32
	_, m := productionScenario(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); io.WriteString(w, `{}`) }, true)
	press(m, "s")
	wantScreen(t, m, "Send this request to production?")
	press(m, "ctrl+c")
	if calls.Load() != 0 {
		t.Fatal("sent after cancelling")
	}
	wantScreen(t, m, "Production cancelled", "0 sent")
	rejectScreen(t, m, "Running Production")
	// Nothing is left running: a new run starts normally.
	press(m, "esc", "s")
	wantScreen(t, m, "Send this request to production?")
}

func TestScenarioWriteStepInProductionNeedsTheNameTyped(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); io.WriteString(w, `{}`) }))
	defer server.Close()
	root, _ := scenarioWorkspace(t, server.URL, "production")
	post := saveCase(t, root, "Create", project.RequestDraft{Module: "api", Method: "POST", URL: "/pets"})
	if _, err := project.SaveScenario(root, project.Scenario{ID: uuid.NewString(), Name: "Write", Steps: []project.ScenarioStep{{ID: "one", CaseID: post.ID}}}, "", false); err != nil {
		t.Fatal(err)
	}
	m := newModel(t, root, 160, 50)
	press(m, "e")
	moveTo(t, m, "production")
	press(m, "enter", "3", "s")
	wantScreen(t, m, "POST /pets changes data in production", "Nothing is sent until the name matches")
	press(m, "y", "enter")
	typeText(m, "prod")
	press(m, "enter")
	wantScreen(t, m, "✕ does not match production")
	if calls.Load() != 0 {
		t.Fatal("sent before the name matched")
	}
	press(m, "ctrl+u")
	typeText(m, "production")
	press(m, "enter")
	if calls.Load() != 1 {
		t.Fatalf("calls=%d", calls.Load())
	}
	wantScreen(t, m, "Write passed")
	// esc at the gate stops the run and says nothing was sent.
	press(m, "esc", "s", "esc")
	wantScreen(t, m, "Write cancelled", "0 sent · 1 not sent")
	if calls.Load() != 1 {
		t.Fatal("cancelled write was sent")
	}
}

func TestScenarioStopsAfterTheCurrentStep(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); io.WriteString(w, `{}`) }))
	defer server.Close()
	root, c := scenarioWorkspace(t, server.URL, "staging")
	project.SaveScenario(root, project.Scenario{ID: uuid.NewString(), Name: "Three", Steps: []project.ScenarioStep{{ID: "one", CaseID: c.ID}, {ID: "two", CaseID: c.ID}, {ID: "three", CaseID: c.ID}}}, "", false)
	m := newModel(t, root, 160, 50)
	press(m, "3")
	// Step 1 is sending when esc is pressed: it finishes, nothing follows.
	_, next := m.Update(send(m, "s")())
	press(m, "esc")
	run(m, next)
	if calls.Load() != 1 {
		t.Fatalf("calls=%d", calls.Load())
	}
	wantScreen(t, m, "Three cancelled at step 1", "1 sent · 2 not sent", "sent before the stop", "not sent")
}

func TestScenarioFailureExplainsAndRunsAgainFromTheFailedStep(t *testing.T) {
	var requests []string
	var failing atomic.Bool
	failing.Store(true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/check" && failing.Load() {
			w.WriteHeader(http.StatusNotFound)
		}
		io.WriteString(w, `{"id":"made-`+strconv.Itoa(len(requests))+`"}`)
	}))
	defer server.Close()
	root, _ := scenarioWorkspace(t, server.URL, "staging")
	make := saveCase(t, root, "Make", project.RequestDraft{Module: "api", Method: "POST", URL: "/make"})
	check := saveCase(t, root, "Check", project.RequestDraft{Module: "api", Method: "GET", URL: "/check?id={{id}}"})
	check.Validation = map[string]any{"assertions": []any{map[string]any{"kind": "status-equals", "value": 200}}}
	check, err := project.SaveCase(root, check.Case, check.Revision, false)
	if err != nil {
		t.Fatal(err)
	}
	project.SaveScenario(root, project.Scenario{ID: uuid.NewString(), Name: "Order", Steps: []project.ScenarioStep{
		{ID: "make", CaseID: make.ID, Extracts: map[string]string{"id": "/id"}},
		{ID: "check", CaseID: check.ID, Bindings: map[string]project.ScenarioBinding{"id": {StepID: "make", Extract: "id"}}},
		{ID: "after", CaseID: make.ID},
	}}, "", false)
	m := newModel(t, root, 160, 50)
	press(m, "3", "s")
	wantScreen(t, m, "Order failed at step 2", "1 passed · 1 failed · 1 skipped", "skipped so they don't act on bad data", "Expected  200", "Actual    404", "run again…")
	press(m, "enter")
	wantScreen(t, m, "Run Order again", "Step 2 failed last time.", "From step 2", "reuses id", "All steps", "sends step 1 again")
	if !selected(m, "From step 2") {
		t.Fatal("from the failed step is not selected")
	}
	failing.Store(false)
	press(m, "enter")
	if len(requests) != 4 || requests[2] != "/check?id=made-1" || requests[3] != "/make" {
		t.Fatalf("%v", requests)
	}
	wantScreen(t, m, "Order passed", "reused from the last run")
	// All steps sends from the start.
	failing.Store(true)
	press(m, "esc", "s", "enter", "j", "enter")
	if len(requests) != 8 || requests[6] != "/make" {
		t.Fatalf("%v", requests)
	}
}

func TestLoginStepPointsToSignIn(t *testing.T) {
	root, add, find := petWorkspace(t, "http://127.0.0.1:1")
	s, err := project.SaveScenario(root, project.Scenario{ID: uuid.NewString(), Name: "Old login", Steps: []project.ScenarioStep{
		{ID: "login", CaseID: add.ID, SecretExtracts: map[string]project.SecretExtraction{"session": {Pointer: "/token", Destinations: []project.CredentialBinding{{Kind: "bearer", Module: "api", Destination: "http://127.0.0.1:1/pets", In: "header", Field: "Authorization"}}}}},
		{ID: "find", CaseID: find.ID},
	}}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	m := newModel(t, root, 160, 50)
	press(m, "3", "enter")
	wantScreen(t, m, s.Name, "Step 1 logs in. Sign-in can replace it")
	press(m, "g", "enter")
	wantScreen(t, m, "This step logs in and passes its token on.", "Use sign-in instead…")
	moveTo(t, m, "Use sign-in instead…")
	press(m, "enter")
	wantScreen(t, m, "Sign in to staging", "Which request signs you in?")
}
