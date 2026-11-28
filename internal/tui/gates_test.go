package tui_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nikhil-sharma-b/reqscope/internal/project"
	"github.com/nikhil-sharma-b/reqscope/internal/tui"
)

// countingServer answers every request with body and counts the calls.
func countingServer(t *testing.T, body string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, body)
	}))
	t.Cleanup(s.Close)
	return s, &calls
}

func calls(t *testing.T, c *atomic.Int32, want int32) {
	t.Helper()
	if got := c.Load(); got != want {
		t.Fatalf("server saw %d requests, want %d", got, want)
	}
}

// productionWorkspace points production at url and switches to it.
func productionWorkspace(t *testing.T, url string) string {
	t.Helper()
	root := workspace(t, url, "staging", false)
	s, _ := project.Load(root)
	prod, _ := s.Resolve("production")
	prod.BaseURLs["api"] = url
	if err := project.SaveEnvironment(root, prod.Environment, prod.Revision, false, false); err != nil {
		t.Fatal(err)
	}
	return root
}

func useProduction(t *testing.T, root string) *tui.Model {
	t.Helper()
	m := newModel(t, root)
	press(m, "e")
	moveTo(t, m, "production")
	press(m, "enter")
	return m
}

func TestG2OriginNotApprovedAsksBeforeSending(t *testing.T) {
	home, _ := countingServer(t, "{}")
	other, otherCalls := countingServer(t, `{"ok":true}`)
	root := workspace(t, home.URL, "staging", true)
	m := newModel(t, root)
	press(m, "n")
	typeText(m, other.URL+"/v2/pets/42")
	press(m, "enter", "s")
	host := strings.TrimPrefix(other.URL, "http://")
	wantScreen(t, m, host+" is not approved for staging", "Asked by GET", "in environment staging",
		"environments › staging › approved origins", "Nothing is sent until you choose", "Cancel, don't send",
		"Approve "+host+" for staging and send", "▲ origin not approved", "enter choose", "esc cancel")
	if !selected(m, "Cancel, don't send") {
		t.Fatalf("cancel is not selected:\n%s", screen(m))
	}
	calls(t, otherCalls, 0)

	// esc and Cancel both go back to the draft with nothing sent.
	press(m, "esc")
	rejectScreen(t, m, "is not approved", "▲ origin not approved")
	wantScreen(t, m, "Not sent")
	press(m, "s", "enter")
	rejectScreen(t, m, "is not approved")
	calls(t, otherCalls, 0)

	press(m, "s", "down", "enter")
	calls(t, otherCalls, 1)
	wantScreen(t, m, "200 OK")

	// The approval belongs to staging alone.
	s, _ := project.Load(root)
	for _, e := range s.Environments {
		approved := strings.Join(e.ApprovedOrigins, " ")
		if e.Name == "staging" && approved != other.URL || e.Name != "staging" && approved != "" {
			t.Fatalf("%s approves %q", e.Name, approved)
		}
	}
	// Approved now, so the next send goes straight out.
	press(m, "s")
	calls(t, otherCalls, 2)
}

func TestG3MissingVariableOpensTheEnvironmentOnIt(t *testing.T) {
	got := make(chan string, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- r.Header.Get("X-Tenant")
		io.WriteString(w, "{}")
	}))
	defer server.Close()
	root := workspace(t, server.URL, "staging", true)
	s, _ := project.Load(root)
	prod, _ := s.Resolve("production")
	prod.Variables["tenantId"] = "prod-tenant"
	project.SaveEnvironment(root, prod.Environment, prod.Revision, false, false)
	saveCase(t, root, "Tenant pets", project.RequestDraft{Module: "api", Method: "GET", URL: "/pets", Headers: []project.RequestField{{Name: "X-Tenant", Value: "{{tenantId}}"}}})
	m := newModel(t, root)
	press(m, "enter", "s")
	wantScreen(t, m, "{{tenantId}} has no value in staging", "production has a value", "Set it once and it is kept for staging",
		"Set tenantId for staging", "Cancel, don't send", "▲ missing variable")
	if !selected(m, "Set tenantId for staging") {
		t.Fatalf("the fix is not selected:\n%s", screen(m))
	}
	if len(got) != 0 {
		t.Fatal("sent with a missing variable")
	}
	press(m, "esc")
	rejectScreen(t, m, "has no value in staging")

	press(m, "s", "enter")
	wantScreen(t, m, "tenantId")
	typeText(m, "acme")
	press(m, "enter", "ctrl+s")
	wantScreen(t, m, "Saved staging")
	if len(got) != 0 {
		t.Fatal("saving the environment sent the request")
	}
	press(m, "s")
	if v := <-got; v != "acme" {
		t.Fatalf("X-Tenant %q", v)
	}
}

func TestG4MissingCredentialOffersToAddIt(t *testing.T) {
	server, n := countingServer(t, "{}")
	root := workspace(t, server.URL, "staging", true)
	// The request refers to a credential staging does not hold.
	saveCase(t, root, "Me", project.RequestDraft{Module: "api", Method: "GET", URL: "/users/me", Headers: []project.RequestField{{Name: "Authorization", Value: "{{secret:petstore-token}}"}}})
	m := newCredentialModel(t, root, project.NewCredentials(&memoryStore{values: map[string]string{}}))
	press(m, "enter", "s")
	wantScreen(t, m, "Credential petstore-token is not in the keychain for staging", "never in project files",
		"Add petstore-token for staging", "Cancel, don't send", "▲ missing credential")
	if !selected(m, "Add petstore-token for staging") {
		t.Fatalf("the fix is not selected:\n%s", screen(m))
	}
	calls(t, n, 0)
	press(m, "enter")
	wantScreen(t, m, "Credential for staging", "petstore-token")
	calls(t, n, 0)
}

func TestG1ProductionReadIsConfirmedWithY(t *testing.T) {
	server, n := countingServer(t, `{"id":42}`)
	root := productionWorkspace(t, server.URL)
	saveCase(t, root, "Read pet", project.RequestDraft{Module: "api", Method: "GET", URL: "/pets/42"})
	m := useProduction(t, root)
	press(m, "enter")
	wantScreen(t, m, "▲ production · saved · Read pet")
	press(m, "s")
	wantScreen(t, m, "Send this request to production?", "It only reads data. Press y to send or esc to cancel.", "y send to production", "esc cancel",
		"▲ PRODUCTION", "▲ production · saved · Read pet", "Not sent. Waiting for your answer.")
	// s opened it; pressing s again never sends.
	press(m, "s")
	calls(t, n, 0)
	wantScreen(t, m, "Send this request to production?")
	press(m, "esc")
	calls(t, n, 0)
	wantScreen(t, m, "Not sent")
	press(m, "s", "y")
	calls(t, n, 1)
	wantScreen(t, m, "200 OK")
}

func TestG5G6ProductionWriteNeedsTheEnvironmentName(t *testing.T) {
	server, n := countingServer(t, "")
	root := productionWorkspace(t, server.URL)
	saveCase(t, root, "Remove pet", project.RequestDraft{Module: "api", Method: "DELETE", URL: "/pets/42"})
	m := useProduction(t, root)
	press(m, "enter", "s")
	wantScreen(t, m, "DELETE /pets/42 changes data in production", "Type production and press enter to send. esc cancels.", "Nothing is sent until the name matches.",
		"environment", "enter send", "esc cancel", "▲ PRODUCTION", "▲ production · saved · Remove pet", "Not sent. Type the environment name.")
	// y is just a letter here.
	press(m, "y")
	calls(t, n, 0)
	press(m, "backspace")
	typeText(m, "prodution")
	press(m, "enter")
	calls(t, n, 0)
	wantScreen(t, m, "✕ does not match production", "prodution", "Not sent. The name did not match.")
	// The text stays for correction.
	for range "prodution" {
		press(m, "backspace")
	}
	typeText(m, "production")
	press(m, "enter")
	calls(t, n, 1)

	// esc backs out with nothing sent.
	press(m, "esc", "s")
	wantScreen(t, m, "changes data in production")
	typeText(m, "production")
	press(m, "esc")
	calls(t, n, 1)
	wantScreen(t, m, "Not sent")
}

func TestG7ResponseWithASecretIsMaskedAndNotStored(t *testing.T) {
	const token = "tok-s3cret-value-77"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":7,"debug":{"token":"`+strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")+`"}}`)
	}))
	defer server.Close()
	root := workspace(t, server.URL, "staging", true)
	vault := project.NewCredentials(&memoryStore{values: map[string]string{}})
	b := project.CredentialBinding{Name: "petstore-token", Kind: "bearer", Module: "api", Destination: server.URL + "/*", In: "header", Field: "Authorization"}
	if err := vault.Save(root, "staging", b, token, false); err != nil {
		t.Fatal(err)
	}
	c := saveCase(t, root, "Me", project.RequestDraft{Module: "api", Method: "GET", URL: "/users/me", Headers: []project.RequestField{{Name: "Authorization", Value: "{{secret:petstore-token}}"}}})
	m := newCredentialModel(t, root, vault)
	press(m, "enter", "s")
	wantScreen(t, m, "Response not stored: it contains the secret petstore-token", "Its staging value came back in the body at $.debug.token",
		"kept out of History and saved requests", "Rotate the token")
	rejectScreen(t, m, token)
	// esc returns to the response, masked and marked not stored.
	press(m, "esc")
	rejectScreen(t, m, "Response not stored: it contains", token)
	wantScreen(t, m, "200 OK", "not stored", "[REDACTED]")
	page, err := project.History(root, c.ID, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 0 {
		t.Fatalf("history kept %d runs", len(page.Items))
	}
}

func TestG8RedirectToAnotherOriginIsStopped(t *testing.T) {
	other, otherCalls := countingServer(t, "{}")
	target := other.URL + "/authorize?client=web"
	var n atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		http.Redirect(w, r, target, http.StatusFound)
	}))
	defer server.Close()
	root := workspace(t, server.URL, "staging", true)
	saveCase(t, root, "Login", project.RequestDraft{Module: "api", Method: "GET", URL: "/login"})
	m := newModel(t, root)
	press(m, "enter", "s")
	wantScreen(t, m, "Redirect stopped: 302 to another origin", "Final destination:", target, "Reqscope never follows a redirect to another origin",
		"Stay on this response", "New request to the raw URL", "its origin needs approval")
	if !selected(m, "Stay on this response") {
		t.Fatalf("stay is not selected:\n%s", screen(m))
	}
	press(m, "esc")
	wantScreen(t, m, "302 Found", "not followed")
	rejectScreen(t, m, "Redirect stopped")
	calls(t, otherCalls, 0)

	press(m, "s", "down", "enter")
	wantScreen(t, m, "a new request", "/authorize")
	calls(t, otherCalls, 0)
	// The new request goes through G2 like any other origin.
	press(m, "s")
	wantScreen(t, m, "is not approved for staging")
	calls(t, otherCalls, 0)
	if n.Load() != 2 {
		t.Fatalf("original server saw %d", n.Load())
	}
}
