package tui_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/nikhil-sharma-b/reqscope/internal/project"
	"github.com/nikhil-sharma-b/reqscope/internal/tui"
)

// authAPI records the Authorization each request to it carried.
func authAPI(t *testing.T) (*httptest.Server, func() []string) {
	var mu sync.Mutex
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, r.URL.Path+" "+r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`[]`))
	}))
	t.Cleanup(server.Close)
	return server, func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := seen
		seen = nil
		return out
	}
}

// openStaging opens staging in the environment manager.
func openStaging(t *testing.T, m *tui.Model) {
	t.Helper()
	manageEnvironments(t, m)
	moveTo(t, m, "staging")
	press(m, "enter")
}

// addCredential types a bearer credential into staging's credential list.
func addCredential(t *testing.T, m *tui.Model, name, value string) {
	t.Helper()
	moveTo(t, m, "Add credential…")
	press(m, "enter")
	typeText(m, name)
	press(m, "tab", "tab", "tab", "tab", "tab")
	typeText(m, value)
	press(m, "tab", "enter")
	if strings.Contains(screen(m), "Save and revoke CLI access") {
		press(m, "down", "enter")
	}
}

// openItems opens a request to GET /items from the contract.
func openItems(t *testing.T, m *tui.Model) {
	t.Helper()
	press(m, "esc", "esc", "esc", "esc")
	press(m, "/", "ctrl+u")
	typeText(m, "items")
	press(m, "enter", "enter")
}

func TestCredentialCoversTheAPIAndRequestsInheritIt(t *testing.T) {
	server, seen := authAPI(t)
	root := shopWorkspace(t, server.URL+"/v2")
	vault := project.NewCredentials(&memoryStore{values: map[string]string{}})
	m := newCredentialModel(t, root, vault)
	openStaging(t, m)
	moveTo(t, m, "Credentials (0)…")
	press(m, "enter", "enter")
	wantScreen(t, m, "Sent with every request to "+server.URL+"/v2")
	rejectScreen(t, m, "Sent to ", "Exact origin and path")
	press(m, "esc")
	addCredential(t, m, "api-token", "token-value-1")
	wantScreen(t, m, "Requests to staging now send api-token")
	rejectScreen(t, m, "token-value-1")
	openItems(t, m)
	wantScreen(t, m, "Auth", "api-token", "inherited from staging")
	press(m, "s")
	poll(t, m)
	if got := strings.Join(seen(), ","); got != "/v2/items Bearer token-value-1" {
		t.Fatalf("request carried %q", got)
	}
	s, _ := project.Load(root)
	e, _ := s.Resolve("staging")
	for id := range e.BaseURLs {
		e.BaseURLs[id] = server.URL + "/v3"
	}
	if err := project.SaveEnvironment(root, e.Environment, e.Revision, false, false); err != nil {
		t.Fatal(err)
	}
	poll(t, m)
	wantScreen(t, m, "api-token", "address changed")
	press(m, "s")
	wantScreen(t, m, "api-token was saved for another address", "Send api-token to "+server.URL+"/v3 from now on")
	moveTo(t, m, "Send api-token to")
	press(m, "enter")
	poll(t, m)
	if got := strings.Join(seen(), ","); got != "/v3/items Bearer token-value-1" {
		t.Fatalf("request carried %q", got)
	}
	wantScreen(t, m, "api-token", "inherited from staging")
}

func TestEnvironmentKeepsItsAuthUntilThePersonPicksAnother(t *testing.T) {
	server, seen := authAPI(t)
	root := shopWorkspace(t, server.URL)
	vault := project.NewCredentials(&memoryStore{values: map[string]string{}})
	m := newCredentialModel(t, root, vault)
	openStaging(t, m)
	moveTo(t, m, "Credentials (0)…")
	press(m, "enter")
	addCredential(t, m, "api-token", "token-value-1")
	addCredential(t, m, "other-token", "token-value-2")
	wantScreen(t, m, "Send other-token with every request?")
	if !selected(m, "Keep api-token for every request") {
		t.Fatalf("keeping the current auth is not selected:\n%s", screen(m))
	}
	press(m, "enter")
	wantScreen(t, m, "Requests to staging still send api-token")
	press(m, "esc")
	moveTo(t, m, "Auth for every request…")
	wantScreen(t, m, "api-token")
	press(m, "enter")
	wantScreen(t, m, "Auth for every request to Shop in staging", "other-token", "No auth")
	moveTo(t, m, "other-token")
	press(m, "enter")
	wantScreen(t, m, "Requests to staging now send other-token")
	openItems(t, m)
	wantScreen(t, m, "other-token", "inherited from staging")
	press(m, "s")
	poll(t, m)
	openStaging(t, m)
	moveTo(t, m, "Auth for every request…")
	press(m, "enter")
	moveTo(t, m, "No auth")
	press(m, "enter")
	openItems(t, m)
	wantScreen(t, m, "no auth", "inherited from staging")
	press(m, "s")
	poll(t, m)
	if got := strings.Join(seen(), ","); got != "/items Bearer token-value-2,/items " {
		t.Fatalf("requests carried %q", got)
	}
}

func TestEndpointAndSavedRequestChooseTheirOwnAuth(t *testing.T) {
	server, seen := authAPI(t)
	root := shopWorkspace(t, server.URL)
	vault := project.NewCredentials(&memoryStore{values: map[string]string{}})
	m := newCredentialModel(t, root, vault)
	openStaging(t, m)
	moveTo(t, m, "Credentials (0)…")
	press(m, "enter")
	addCredential(t, m, "api-token", "token-value-1")
	openItems(t, m)
	moveTo(t, m, "inherited from staging")
	press(m, "enter")
	wantScreen(t, m, "Auth for GET /items", "Every request to GET /items follows this choice.", "No auth")
	if !selected(m, "Inherit from staging (api-token)") {
		t.Fatalf("inheriting is not selected:\n%s", screen(m))
	}
	moveTo(t, m, "No auth")
	press(m, "enter")
	wantScreen(t, m, "no auth", "set for this endpoint")
	press(m, "s")
	poll(t, m)
	press(m, "ctrl+s", "ctrl+u")
	typeText(m, "Items")
	press(m, "enter")
	wantScreen(t, m, "saved · Items")
	moveTo(t, m, "set for this endpoint")
	press(m, "enter")
	wantScreen(t, m, "Auth for Items", "Only this saved request follows this choice.")
	if !selected(m, "Inherit from GET /items (no auth)") {
		t.Fatalf("inheriting is not selected:\n%s", screen(m))
	}
	moveTo(t, m, "api-token")
	press(m, "enter")
	wantScreen(t, m, "api-token", "set for this request", "edited · Items")
	press(m, "s")
	poll(t, m)
	press(m, "ctrl+s")
	wantScreen(t, m, "saved · Items")
	if cases, _ := project.Cases(root); len(cases) != 1 || cases[0].Request.Auth != project.AuthSecret("api-token") {
		t.Fatalf("saved request: %+v", cases)
	}
	if got := strings.Join(seen(), ","); got != "/items ,/items Bearer token-value-1" {
		t.Fatalf("requests carried %q", got)
	}
}

const healthSpec = `openapi: 3.1.0
info: {title: Shop, version: '1'}
paths:
  /items:
    get: {summary: List items, responses: {'200': {description: OK}}}
  /health:
    get: {summary: Health, security: [], responses: {'200': {description: OK}}}
`

func TestPublicEndpointAndMissingCredentialSayWhy(t *testing.T) {
	server, seen := authAPI(t)
	root := workspace(t, server.URL, "staging", true)
	file := filepath.Join(t.TempDir(), "shop.yaml")
	os.WriteFile(file, []byte(healthSpec), 0600)
	spec, err := project.ImportSpecification(root, file, false)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := project.Load(root)
	e, _ := s.Resolve("staging")
	e.BaseURLs[spec.ModuleID] = server.URL
	if err := project.SaveEnvironment(root, e.Environment, e.Revision, false, false); err != nil {
		t.Fatal(err)
	}
	vault := project.NewCredentials(&memoryStore{values: map[string]string{}})
	m := newCredentialModel(t, root, vault)
	openStaging(t, m)
	moveTo(t, m, "Credentials (0)…")
	press(m, "enter")
	addCredential(t, m, "api-token", "token-value-1")
	press(m, "esc", "esc", "esc", "esc", "/", "ctrl+u")
	typeText(m, "health")
	press(m, "enter", "enter")
	wantScreen(t, m, "no auth", "the contract marks it public")
	press(m, "s")
	poll(t, m)
	if err := project.SetEndpointAuth(root, spec.ModuleID, "GET", "/items", project.AuthSecret("gone-token")); err != nil {
		t.Fatal(err)
	}
	poll(t, m)
	openItems(t, m)
	wantScreen(t, m, "gone-token", "missing in staging")
	press(m, "s")
	wantScreen(t, m, "gone-token is missing in staging", "Every request to GET /items sends gone-token.", "Add gone-token to staging…")
	moveTo(t, m, "Inherit instead")
	press(m, "enter")
	poll(t, m)
	wantScreen(t, m, "api-token", "inherited from staging")
	if got := strings.Join(seen(), ","); got != "/health ,/items Bearer token-value-1" {
		t.Fatalf("requests carried %q", got)
	}
}

func TestSigningInAfterACredentialAsksBeforeTakingOver(t *testing.T) {
	server, _ := shopServer(t)
	root := shopWorkspace(t, server.URL)
	vault := project.NewCredentials(&memoryStore{values: map[string]string{}})
	m := newCredentialModel(t, root, vault)
	openStaging(t, m)
	moveTo(t, m, "Credentials (0)…")
	press(m, "enter")
	addCredential(t, m, "api-token", "token-value-1")
	press(m, "esc", "esc", "esc")
	openSignIn(t, m)
	press(m, "enter")
	typeText(m, "dev@example.com")
	press(m, "tab")
	typeText(m, "pass-word-1")
	press(m, "enter", "enter", "enter")
	wantScreen(t, m, "Send sign-in with every request?")
	if !selected(m, "Keep api-token for every request") {
		t.Fatalf("keeping the credential is not selected:\n%s", screen(m))
	}
	press(m, "enter")
	wantScreen(t, m, "Requests to staging still send api-token")
	openItems(t, m)
	wantScreen(t, m, "api-token", "inherited from staging")
	rejectScreen(t, m, "signed in ·")
}

func TestReplacingACredentialKeptForOneAddressKeepsItsScope(t *testing.T) {
	server, _ := authAPI(t)
	root := shopWorkspace(t, server.URL)
	vault := project.NewCredentials(&memoryStore{values: map[string]string{}})
	narrow := project.CredentialBinding{Name: "spec-key", Kind: "bearer", Module: "api", Destination: server.URL + "/openapi.json", In: "header", Field: "Authorization"}
	if err := vault.Save(root, "staging", narrow, "old-value", false); err != nil {
		t.Fatal(err)
	}
	m := newCredentialModel(t, root, vault)
	openStaging(t, m)
	moveTo(t, m, "Credentials (1)…")
	press(m, "enter")
	moveTo(t, m, "spec-key")
	press(m, "enter")
	moveTo(t, m, "Replace the value…")
	press(m, "enter")
	wantScreen(t, m, "Only to "+server.URL+"/openapi.json")
	press(m, "tab", "tab", "tab", "tab", "tab", "tab")
	typeText(m, "new-value")
	press(m, "tab", "enter")
	if strings.Contains(screen(m), "Replace credential") {
		press(m, "down", "enter")
	}
	rejectScreen(t, m, "with every request?")
	states, _ := vault.Inspect(root, "staging")
	if len(states) != 1 || states[0].Binding.Destination != narrow.Destination {
		t.Fatalf("replacing widened the credential: %+v", states)
	}
}

func TestAddingAnotherAuthAsksEvenAfterNoAuthWasChosen(t *testing.T) {
	server, _ := authAPI(t)
	root := shopWorkspace(t, server.URL)
	vault := project.NewCredentials(&memoryStore{values: map[string]string{}})
	m := newCredentialModel(t, root, vault)
	openStaging(t, m)
	moveTo(t, m, "Credentials (0)…")
	press(m, "enter")
	addCredential(t, m, "api-token", "token-value-1")
	press(m, "esc")
	moveTo(t, m, "Auth for every request…")
	press(m, "enter")
	moveTo(t, m, "No auth")
	press(m, "enter", "k")
	moveTo(t, m, "Credentials (1)…")
	press(m, "enter")
	addCredential(t, m, "other-token", "token-value-2")
	wantScreen(t, m, "Send other-token with every request?")
	if !selected(m, "Keep no auth for every request") {
		t.Fatalf("keeping no auth is not selected:\n%s", screen(m))
	}
	press(m, "enter")
	wantScreen(t, m, "Requests to staging still send no auth")
}

func TestDeletingTheDefaultCredentialLeavesTheChoiceVisible(t *testing.T) {
	server, _ := authAPI(t)
	root := shopWorkspace(t, server.URL)
	vault := project.NewCredentials(&memoryStore{values: map[string]string{}})
	m := newCredentialModel(t, root, vault)
	openStaging(t, m)
	moveTo(t, m, "Credentials (0)…")
	press(m, "enter")
	addCredential(t, m, "api-token", "token-value-1")
	moveTo(t, m, "api-token")
	press(m, "enter")
	moveTo(t, m, "Delete…")
	press(m, "enter", "down", "enter")
	press(m, "esc")
	moveTo(t, m, "Auth for every request…")
	wantScreen(t, m, "api-token")
	openItems(t, m)
	wantScreen(t, m, "api-token", "missing in staging")
}

func TestChosenSignInMissingFromTheEnvironmentOffersToInherit(t *testing.T) {
	server, seen := authAPI(t)
	root := workspace(t, server.URL, "staging", true)
	file := filepath.Join(t.TempDir(), "shop.yaml")
	os.WriteFile(file, []byte(healthSpec), 0600)
	spec, err := project.ImportSpecification(root, file, false)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := project.Load(root)
	e, _ := s.Resolve("staging")
	e.BaseURLs[spec.ModuleID] = server.URL
	if err := project.SaveEnvironment(root, e.Environment, e.Revision, false, false); err != nil {
		t.Fatal(err)
	}
	if err := project.SetEndpointAuth(root, spec.ModuleID, "GET", "/items", project.AuthSignIn); err != nil {
		t.Fatal(err)
	}
	m := newCredentialModel(t, root, project.NewCredentials(&memoryStore{values: map[string]string{}}))
	openItems(t, m)
	wantScreen(t, m, "sign-in", "missing in staging")
	press(m, "s")
	wantScreen(t, m, "staging has no sign-in", "Set up sign-in for staging…")
	moveTo(t, m, "Inherit instead")
	press(m, "enter")
	poll(t, m)
	if got := strings.Join(seen(), ","); got != "/items " {
		t.Fatalf("requests carried %q", got)
	}
}
