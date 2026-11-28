package tui_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

func TestHistoryListsAndFindsRunsAtMinimumSize(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "orders"):
			w.WriteHeader(404)
		case strings.Contains(r.URL.Path, "pets"):
			w.WriteHeader(503)
		}
	}))
	defer server.Close()
	root := workspace(t, server.URL, "staging", false)
	m := newModel(t, root, 80, 24)
	press(m, "2")
	wantScreen(t, m, "No runs yet", "Send one from 1 Endpoints")

	for _, path := range []string{"/store/orders/418", "/pets/" + strings.Repeat("inventory/", 8)} {
		if _, err := project.Send(context.Background(), root, "staging", project.RequestDraft{Module: "api", Method: "GET", URL: path}, project.SendOptions{Interactive: true}); err != nil {
			t.Fatal(err)
		}
	}
	press(m, "1", "2")
	wantScreen(t, m, "1 Endpoints", "2 History", "3 Scenarios", "Recent", "503", "404", "GET", "/store/orders", "staging", "just now", "open run", "mark", "find", "actions")
	rejectScreen(t, m, strings.Repeat("inventory/", 8))
	for _, tc := range []struct{ query, want, absent string }{
		{"orders", "/store/orders", "/pets/"},
		{"404", "/store/orders", "/pets/"},
		{"5xx", "/pets/", "/store/orders"},
		{"staging", "2 of 2", "No runs match"},
		{"418", "No runs match 418", "/store/orders"},
	} {
		press(m, "/")
		typeText(m, tc.query)
		wantScreen(t, m, tc.want)
		rejectScreen(t, m, tc.absent)
		press(m, "esc")
		wantScreen(t, m, "503", "404")
	}
	press(m, "space", "down", "space", "enter")
	wantScreen(t, m, "Compare runs", "Status", "503", "404")
}

func TestHistoryReopensWithCurrentEnvironmentCredentials(t *testing.T) {
	for _, tc := range []struct{ name, kind, media, template string }{
		{"nested JSON", "json", "application/json", `{"nested": {"token": "{{secret:body-token}}"} }`},
		{"XML", "raw", "application/xml", `<request><token>{{secret:body-token}}</token></request>`},
		{"plain text secret field", "raw", "text/plain", `token={{secret:body-token}}`},
		{"plain text ordinary field", "raw", "text/plain", `value={{secret:body-token}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testHistoryReopen(t, tc.kind, tc.media, tc.template)
		})
	}
}

func testHistoryReopen(t *testing.T, kind, media, template string) {
	t.Helper()
	got := make(chan string, 2)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || kind == "json" && !json.Valid(body) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		got <- r.URL.RequestURI() + " " + r.Header.Get("Authorization") + "\n" + string(body)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":42,"name":"Biscuit"}`)
	})
	staging := httptest.NewServer(handler)
	defer staging.Close()
	local := httptest.NewServer(handler)
	defer local.Close()
	root, ids := responseWorkspace(t, staging.URL)
	request, _, err := project.ContractDraft(root, ids["GET /pets/{petId}"])
	if err != nil {
		t.Fatal(err)
	}
	request.Path["petId"] = "42"
	request.Query = []project.RequestField{{Name: "view", Value: "full"}}
	request.Headers = []project.RequestField{{Name: "Authorization", Value: "{{secret:pet-token}}"}}
	request.BodyType, request.ContentType, request.Body = kind, media, template
	s, err := project.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	env, err := s.Resolve("local")
	if err != nil {
		t.Fatal(err)
	}
	env.BaseURLs[request.Module] = local.URL + "/different"
	if err = project.SaveEnvironment(root, env.Environment, env.Revision, false, false); err != nil {
		t.Fatal(err)
	}
	vault := project.NewCredentials(&memoryStore{values: map[string]string{}})
	for _, where := range []struct{ name, dest, token string }{
		{"staging", staging.URL + "/v2/*", "old-history-token"},
		{"local", local.URL + "/different/*", "current-history-token"},
	} {
		binding := project.CredentialBinding{Name: "pet-token", Kind: "bearer", Module: request.Module,
			Destination: where.dest, In: "header", Field: "Authorization"}
		if err = vault.Save(root, where.name, binding, where.token, false); err != nil {
			t.Fatal(err)
		}
		binding.Name, binding.Kind, binding.In, binding.Field = "body-token", "api-key", "body", ""
		if err = vault.Save(root, where.name, binding, "body-"+where.token, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := project.Send(context.Background(), root, "staging", request, project.SendOptions{Credentials: vault, Interactive: true}); err != nil {
		t.Fatal(err)
	}
	select {
	case sent := <-got:
		line, body, _ := strings.Cut(sent, "\n")
		if line != "/v2/pets/42?view=full Bearer old-history-token" || !strings.Contains(body, "body-old-history-token") {
			t.Fatal(sent)
		}
	default:
		t.Fatal("initial request did not reach the server with a valid body")
	}
	if err = project.SelectEnvironment(root, env.ID); err != nil {
		t.Fatal(err)
	}
	m := newCredentialModel(t, root, vault)
	press(m, "2", "enter")
	wantScreen(t, m, "GET /pets/{petId}", "Request", "?view = full", "••••••••", "Response", "Biscuit", "Matches the contract")
	rejectScreen(t, m, "old-history-token", "current-history-token")
	press(m, "enter")
	wantScreen(t, m, local.URL+"/different/pets/42", "unsaved", "from the run", "Hidden values come from local")
	rejectScreen(t, m, "old-history-token", "current-history-token", "Biscuit")
	press(m, "s")
	wantScreen(t, m, "200 OK", "Biscuit")
	select {
	case sent := <-got:
		line, body, _ := strings.Cut(sent, "\n")
		if line != "/different/pets/42?view=full Bearer current-history-token" || !strings.Contains(body, "body-current-history-token") {
			t.Fatal(sent)
		}
	default:
		t.Fatal("reopened request was not sent")
	}
}

func TestHistoryComparesResponsesAndDeletesPinnedRun(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Ignored", r.URL.Query().Get("ignored"))
		w.Header().Set("Set-Cookie", "session="+r.URL.Query().Get("ignored"))
		if r.URL.Query().Get("view") == "changed" {
			w.Header().Set("X-Page", "missing")
			w.WriteHeader(404)
			io.WriteString(w, `{"id":42,"name":"Adopted","code":"bad"}`)
			return
		}
		w.Header().Set("X-Page", "found")
		io.WriteString(w, `{"id":42,"name":"Biscuit","token":"`+r.URL.Query().Get("ignored")+`"}`)
	}))
	defer server.Close()
	root, ids := responseWorkspace(t, server.URL)
	c := saveCase(t, root, "Pet", project.RequestDraft{EndpointID: ids["GET /pets/{petId}"],
		Path: map[string]string{"petId": "42"}, URL: "/pets/{petId}?view={{view}}&ignored={{ignored}}"})
	c.ComparisonIgnore = project.IgnoreRules{Headers: []string{"X-Ignored", "Date", "Set-Cookie"}, JSONPointers: []string{"/token"}}
	if _, err := project.SaveCase(root, c.Case, c.Revision, false); err != nil {
		t.Fatal(err)
	}
	for n, view := range []string{"same", "same", "changed"} {
		if _, err := project.SendCase(context.Background(), root, "staging", c.ID,
			map[string]string{"view": view, "ignored": string(rune('a' + n))}, project.SendOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	m := newModel(t, root, 120, 42)
	press(m, "2", "enter")
	wantScreen(t, m, "1 difference from the contract", "expected integer", "Adopted")
	press(m, "esc", "space", "j", "space", "enter")
	wantScreen(t, m, "Compare GET /pets/{petId}", "Body", "/name", "Adopted", "Biscuit", "Status", "404", "200",
		"Headers", "x-page", "Ignored:", "X-Ignored")
	press(m, "esc", "esc", "space", "j", "space", "enter")
	wantScreen(t, m, "Responses match", "Status, headers and body are the same.", "Ignored:")
	press(m, "esc", "esc", ":", "down", "enter")
	wantScreen(t, m, "Pinned", "Recent")
	press(m, ":")
	wantScreen(t, m, "Unpin")
	press(m, "down", "down", "enter")
	wantScreen(t, m, "Delete this run?", "sanitized request, response and check results and pin", "Keep run", "can't be undone")
	press(m, "enter")
	wantScreen(t, m, "History 3")
	press(m, ":", "down", "down", "enter", "down", "enter")
	wantScreen(t, m, "Run deleted", "History 2", "404")
	rejectScreen(t, m, "Unpin", "Pinned")
}
