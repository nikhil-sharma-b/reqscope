package tui_test

import (
	"context"
	"encoding/json"
	"io"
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

const shopSpec = `openapi: 3.1.0
info: {title: Shop, version: '1'}
paths:
  /auth/login:
    post:
      summary: Log in
      requestBody:
        content:
          application/json:
            schema: {type: object, properties: {email: {type: string, format: email}, password: {type: string}}}
      responses: {'200': {description: OK}}
  /auth/refresh:
    post:
      summary: Refresh the token
      requestBody:
        content:
          application/json:
            schema: {type: object, properties: {refreshToken: {type: string}}}
      responses: {'200': {description: OK}}
  /items:
    get: {summary: List items, responses: {'200': {description: OK}}}
`

// shopServer signs in with one password and serves /items to the newest token.
func shopServer(t *testing.T) (*httptest.Server, func() []string) {
	var mu sync.Mutex
	var calls []string
	issued, valid := 0, ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		var in map[string]string
		json.NewDecoder(r.Body).Decode(&in)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/auth/login":
			if in["password"] != "pass-word-1" {
				w.WriteHeader(401)
				io.WriteString(w, `{"message":"Wrong email or password"}`)
				return
			}
			issued++
			valid = "access-token-" + string(rune('0'+issued))
			json.NewEncoder(w).Encode(map[string]any{"accessToken": valid, "refreshToken": "refresh-token", "expiresIn": 900})
		case "/items":
			if r.Header.Get("Authorization") != "Bearer "+valid {
				w.WriteHeader(401)
				return
			}
			io.WriteString(w, `[]`)
		}
	}))
	t.Cleanup(server.Close)
	return server, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), calls...) }
}

func shopWorkspace(t *testing.T, url string) string {
	t.Helper()
	return specWorkspace(t, url, shopSpec)
}

// specWorkspace imports spec and points staging at url, approved.
func specWorkspace(t *testing.T, url, specText string) string {
	t.Helper()
	root := workspace(t, url, "staging", true)
	file := filepath.Join(t.TempDir(), "spec.yaml")
	os.WriteFile(file, []byte(specText), 0600)
	spec, err := project.ImportSpecification(root, file, false)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := project.Load(root)
	e, _ := s.Resolve("staging")
	e.BaseURLs[spec.ModuleID] = url
	if err := project.SaveEnvironment(root, e.Environment, e.Revision, false, false); err != nil {
		t.Fatal(err)
	}
	review, _ := project.ReviewAccess(root, "staging")
	if err := project.ApproveAccess(root, review); err != nil {
		t.Fatal(err)
	}
	return root
}

func openSignIn(t *testing.T, m *tui.Model) {
	t.Helper()
	press(m, ":")
	typeText(m, "sign in")
	press(m, "enter")
}

func TestSignInIsPickRequestTypeDetailsDone(t *testing.T) {
	server, calls := shopServer(t)
	root := shopWorkspace(t, server.URL)
	vault := project.NewCredentials(&memoryStore{values: map[string]string{}})
	m := newCredentialModel(t, root, vault)
	openSignIn(t, m)
	wantScreen(t, m, "Sign in to staging", "Which request signs you in?", "POST /auth/login")
	if !selected(m, "POST /auth/login") {
		t.Fatalf("the login request is not suggested first:\n%s", screen(m))
	}
	press(m, "enter")
	wantScreen(t, m, "Email", "Password", "never written to project files")
	for _, line := range strings.Split(screen(m), "\n") {
		if strings.Contains(line, "Password") && strings.Contains(line, "string") {
			t.Fatalf("the password shows an example:\n%s", screen(m))
		}
	}
	typeText(m, "dev@example.com")
	press(m, "tab")
	typeText(m, "wrong-pass")
	press(m, "enter", "enter")
	wantScreen(t, m, "Wrong email or password", "Email")
	press(m, "up", "ctrl+u")
	typeText(m, "pass-word-1")
	rejectScreen(t, m, "pass-word-1")
	press(m, "enter", "enter")
	wantScreen(t, m, "staging accepted your details", "accessToken", "refreshToken", "POST /auth/refresh", "Nothing is kept until you choose Done")
	rejectScreen(t, m, "access-token-")
	if status, _ := vault.SignInStatus(root, "staging"); status.SetUp {
		t.Fatal("kept before Done")
	}
	press(m, "enter")
	wantScreen(t, m, "Signed in to staging")
	status, err := vault.SignInStatus(root, "staging")
	if err != nil || !status.SignedIn || !status.Refresh {
		t.Fatalf("status = %+v, %v", status, err)
	}
	s, _ := project.Load(root)
	e, _ := s.Resolve("staging")
	if e.SignIn == nil || e.SignIn.Path != "/auth/login" || e.SignIn.Refresh == nil || e.SignIn.Refresh.Field != "refreshToken" || !e.SignIn.Renew.On401 {
		t.Fatalf("sign-in = %+v", e.SignIn)
	}
	result, err := project.Send(context.Background(), root, "staging", project.RequestDraft{Module: e.SignIn.Module, Method: "GET", URL: "/items"}, project.SendOptions{Credentials: vault, Interactive: true})
	if err != nil || result.Status != 200 {
		t.Fatalf("request after sign-in: %+v %v %v", result, err, calls())
	}
}

func TestSignInMenuShowsStateAndSignsOut(t *testing.T) {
	server, _ := shopServer(t)
	root := shopWorkspace(t, server.URL)
	vault := project.NewCredentials(&memoryStore{values: map[string]string{}})
	m := newCredentialModel(t, root, vault)
	openSignIn(t, m)
	press(m, "enter")
	typeText(m, "dev@example.com")
	press(m, "tab")
	typeText(m, "pass-word-1")
	press(m, "enter", "enter", "enter")
	manageEnvironments(t, m)
	moveTo(t, m, "staging")
	press(m, "enter")
	moveTo(t, m, "Sign-in…")
	wantScreen(t, m, "signed in · expires in 1")
	press(m, "enter")
	wantScreen(t, m, "Sign-in · staging", "POST /auth/login", "kept in the system keychain", "renews after a 401")
	moveTo(t, m, "Sign out")
	press(m, "enter")
	wantScreen(t, m, "Signed out of staging")
	if status, _ := vault.SignInStatus(root, "staging"); status.SignedIn || !status.Details {
		t.Fatalf("status = %+v", status)
	}
	press(m, "enter")
	wantScreen(t, m, "Signed out")
	if !selected(m, "Sign in") {
		t.Fatalf("signing in again is not first:\n%s", screen(m))
	}
	press(m, "enter")
	if status, _ := vault.SignInStatus(root, "staging"); !status.SignedIn {
		t.Fatalf("did not sign in again: %+v", status)
	}
	press(m, "enter")
	moveTo(t, m, "Remove sign-in…")
	press(m, "enter")
	if !selected(m, "Keep sign-in") {
		t.Fatal("removing sign-in was selected by default")
	}
	press(m, "down", "enter")
	if status, _ := vault.SignInStatus(root, "staging"); status.SetUp {
		t.Fatal("sign-in not removed")
	}
}

func TestUnauthorizedResponseOffersToSetUpSignIn(t *testing.T) {
	server, _ := shopServer(t)
	root := shopWorkspace(t, server.URL)
	m := newCredentialModel(t, root, project.NewCredentials(&memoryStore{values: map[string]string{}}))
	press(m, "/")
	typeText(m, "items")
	press(m, "enter", "enter", "s")
	wantScreen(t, m, "401", "Set up sign-in")
	press(m, ":")
	if !selected(m, "Sign in…") {
		t.Fatalf("sign-in is not offered first:\n%s", screen(m))
	}
	press(m, "enter")
	wantScreen(t, m, "Which request signs you in?")
	_ = strings.Contains
}

const guestSpec = `openapi: 3.1.0
info: {title: Guest, version: '1'}
paths:
  /auth/temporary:
    post: {summary: Start a guest session, responses: {'200': {description: OK}}}
  /items:
    get: {summary: List items, responses: {'200': {description: OK}}}
`

func TestSignInWithoutDetailsAsksForNone(t *testing.T) {
	server := guestAPI(t, "POST")
	root := specWorkspace(t, server.URL, guestSpec)
	vault := project.NewCredentials(&memoryStore{values: map[string]string{}})
	m := newCredentialModel(t, root, vault)
	openSignIn(t, m)
	moveTo(t, m, "POST /auth/temporary")
	press(m, "enter")
	wantScreen(t, m, "sends no details", "Keep them")
	rejectScreen(t, m, "Username", "Password")
	press(m, "enter")
	wantScreen(t, m, "staging signed you in", "session")
	rejectScreen(t, m, "session-1", "your details")
	press(m, "enter")
	wantScreen(t, m, "Signed in to staging")
	s, _ := project.Load(root)
	e, _ := s.Resolve("staging")
	result, err := project.Send(context.Background(), root, "staging", project.RequestDraft{Module: e.SignIn.Module, Method: "GET", URL: "/items"}, project.SendOptions{Credentials: vault, Interactive: true})
	if err != nil || result.Status != 200 {
		t.Fatalf("request after sign-in: %+v %v", result, err)
	}
}

// guestAPI hands out a session to method on /auth/temporary and serves
// other paths to it as a bearer token. Another method gets a 404.
func guestAPI(t *testing.T, method string) *httptest.Server {
	var mu sync.Mutex
	valid := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/auth/temporary" {
			if r.Method != method {
				w.WriteHeader(404)
				return
			}
			valid = "session-1"
			io.WriteString(w, `{"session":"session-1"}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+valid {
			w.WriteHeader(401)
			return
		}
		io.WriteString(w, `[]`)
	}))
	t.Cleanup(server.Close)
	return server
}

// wantItems sends GET /items to staging and wants it accepted.
func wantItems(t *testing.T, root string, vault *project.Credentials) {
	t.Helper()
	result, err := project.Send(context.Background(), root, "staging", project.RequestDraft{Module: "api", Method: "GET", URL: "/items"}, project.SendOptions{Credentials: vault, Interactive: true})
	if err != nil || result.Status != 200 {
		t.Fatalf("request after sign-in: %+v %v", result, err)
	}
}

func TestSignInTypedPathTakesAMethod(t *testing.T) {
	server := guestAPI(t, "GET")
	root := workspace(t, server.URL, "staging", true)
	vault := project.NewCredentials(&memoryStore{values: map[string]string{}})
	m := newCredentialModel(t, root, vault)
	openSignIn(t, m)
	moveTo(t, m, "Type its path…")
	press(m, "enter")
	typeText(m, "get /auth/temporary")
	press(m, "enter")
	wantScreen(t, m, "GET /auth/temporary", "sends no details")
	rejectScreen(t, m, "Username", "Password")
	press(m, "enter")
	wantScreen(t, m, "staging signed you in")
	press(m, "enter")
	wantScreen(t, m, "Signed in to staging")
	wantItems(t, root, vault)
}

func TestSignInOffersSavedRequests(t *testing.T) {
	server := guestAPI(t, "GET")
	root := workspace(t, server.URL, "staging", true)
	saveCase(t, root, "Guest session", project.RequestDraft{Module: "api", Method: "GET", URL: "/auth/temporary", BodyType: "raw", Auth: "none"})
	saveCase(t, root, "Log in", project.RequestDraft{Module: "api", Method: "POST", URL: "/auth/login", BodyType: "json", Body: `{"email":"dev@example.com","rememberMe":true}`})
	saveCase(t, root, "One item", project.RequestDraft{Module: "api", Method: "GET", URL: "/items/1", BodyType: "raw"})
	vault := project.NewCredentials(&memoryStore{values: map[string]string{}})
	m := newCredentialModel(t, root, vault)
	openSignIn(t, m)
	wantScreen(t, m, "POST /auth/login", "Log in", "GET /auth/temporary", "Guest session")
	rejectScreen(t, m, "GET /items/1")
	if !selected(m, "POST /auth/login") {
		t.Fatalf("the login request is not suggested first:\n%s", screen(m))
	}
	press(m, "enter")
	wantScreen(t, m, "Email", "Remember me", "dev@example.com")
	press(m, "esc")
	openSignIn(t, m)
	moveTo(t, m, "GET /auth/temporary")
	press(m, "enter")
	wantScreen(t, m, "sends no details")
	press(m, "enter")
	wantScreen(t, m, "staging signed you in")
	press(m, "enter")
	wantScreen(t, m, "Signed in to staging")
	wantItems(t, root, vault)
}
