package project_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

// authServer is an API with a sign-in, a refresh and one protected route.
// Each sign-in and refresh issues the next token; only the newest works.
type authServer struct {
	mu          sync.Mutex
	server      *httptest.Server
	issued      int
	valid       string
	refresh     string
	expires     any
	calls       []string
	auth        []string
	failRefresh bool
	body        func(access, refresh string) map[string]any
}

func newAuthServer(t *testing.T) *authServer {
	a := &authServer{expires: 900}
	a.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.calls = append(a.calls, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		issue := func() {
			a.issued++
			a.valid, a.refresh = fmt.Sprintf("access-token-%d", a.issued), fmt.Sprintf("refresh-token-%d", a.issued)
			body := map[string]any{"accessToken": a.valid, "refreshToken": a.refresh, "expiresIn": a.expires}
			if a.body != nil {
				body = a.body(a.valid, a.refresh)
			}
			json.NewEncoder(w).Encode(body)
		}
		switch r.URL.Path {
		case "/auth/login":
			var in map[string]any
			json.NewDecoder(r.Body).Decode(&in)
			if in["password"] != "pass-word-1" {
				w.WriteHeader(401)
				io.WriteString(w, `{"message":"Wrong email or password"}`)
				return
			}
			issue()
		case "/auth/refresh":
			var in map[string]any
			json.NewDecoder(r.Body).Decode(&in)
			if a.failRefresh || in["refreshToken"] != a.refresh {
				w.WriteHeader(401)
				return
			}
			issue()
		default:
			a.auth = append(a.auth, r.Header.Get("Authorization"))
			if r.Header.Get("Authorization") != "Bearer "+a.valid {
				w.WriteHeader(401)
				io.WriteString(w, `{"error":"unauthorized"}`)
				return
			}
			io.WriteString(w, `{"items":[1,2]}`)
		}
	}))
	t.Cleanup(a.server.Close)
	return a
}

// expire makes the current access token stop working, as if it timed out.
func (a *authServer) expire() { a.with(func() { a.valid = "expired" }) }

func (a *authServer) with(f func()) { a.mu.Lock(); defer a.mu.Unlock(); f() }

func (a *authServer) sent() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.auth...)
}

func (a *authServer) count(call string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, c := range a.calls {
		if c == call {
			n++
		}
	}
	return n
}

var allRules = project.SignInRenew{BeforeExpiry: true, On401: true, SignInAgain: true}

func signedIn(t *testing.T, a *authServer, root string, vault *project.Credentials, choice project.SignIn, session bool) {
	t.Helper()
	attempt, err := vault.TrySignIn(context.Background(), root, "staging", project.SignIn{Module: "api", Method: "POST", Path: "/auth/login"},
		map[string]any{"email": "dev@example.com", "password": "pass-word-1"}, session)
	if err != nil {
		t.Fatal(err)
	}
	if choice.AccessToken == "" {
		choice.AccessToken = attempt.AccessToken
	}
	if choice.RefreshToken == "" {
		choice.RefreshToken = attempt.RefreshToken
	}
	if choice.ExpiresIn == "" {
		choice.ExpiresIn = attempt.ExpiresIn
	}
	if err := vault.FinishSignIn(root, attempt, choice); err != nil {
		t.Fatal(err)
	}
}

var getItems = project.RequestDraft{Module: "api", Method: "GET", URL: "/items"}

func TestSignInSendsTheAccessTokenWithEveryRequest(t *testing.T) {
	a := newAuthServer(t)
	root := requestWorkspace(t, a.server.URL)
	store := &credentialStore{values: map[string]string{}}
	vault := project.NewCredentials(store)
	attempt, err := vault.TrySignIn(context.Background(), root, "staging", project.SignIn{Module: "api", Method: "POST", Path: "/auth/login"},
		map[string]any{"email": "dev@example.com", "password": "pass-word-1"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if attempt.AccessToken != "/accessToken" || attempt.RefreshToken != "/refreshToken" || attempt.ExpiresIn != "/expiresIn" {
		t.Fatalf("tokens not found: %+v", attempt)
	}
	b, _ := json.Marshal(attempt)
	if strings.Contains(string(b), "access-token-1") || strings.Contains(string(b), "refresh-token-1") {
		t.Fatalf("attempt shows a token: %s", b)
	}
	if err := vault.FinishSignIn(root, attempt, project.SignIn{AccessToken: attempt.AccessToken, RefreshToken: attempt.RefreshToken, ExpiresIn: attempt.ExpiresIn, Renew: allRules}); err != nil {
		t.Fatal(err)
	}
	result, err := project.Send(context.Background(), root, "staging", getItems, project.SendOptions{Credentials: vault})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != 200 || result.SignIn == nil || !result.SignIn.Sent {
		t.Fatalf("token not sent: %+v", result)
	}
	out, _ := json.Marshal(result)
	if strings.Contains(string(out), "access-token-1") {
		t.Fatalf("output shows the token: %s", out)
	}
	status, err := vault.SignInStatus(root, "staging")
	if err != nil {
		t.Fatal(err)
	}
	if !status.SetUp || !status.SignedIn || !status.Details || status.ExpiresAt == nil || time.Until(*status.ExpiresAt) < 14*time.Minute {
		t.Fatalf("status = %+v", status)
	}
	// Nothing secret lands in project files or local access state.
	var files []string
	filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			files = append(files, p)
		}
		return nil
	})
	accessDir := filepath.Join(os.Getenv("XDG_DATA_HOME"), "reqscope", "access")
	entries, _ := os.ReadDir(accessDir)
	for _, e := range entries {
		files = append(files, filepath.Join(accessDir, e.Name()))
	}
	sawSignIn := false
	for _, f := range files {
		b, _ := os.ReadFile(f)
		for _, secret := range []string{"access-token-1", "refresh-token-1", "pass-word-1"} {
			if strings.Contains(string(b), secret) {
				t.Fatalf("%s holds %s", f, secret)
			}
		}
		sawSignIn = sawSignIn || strings.Contains(string(b), "signIn:")
	}
	if !sawSignIn {
		t.Fatal("environment file does not describe the sign-in")
	}
}

func TestSignInFailureSaysWhyWithoutSavingAnything(t *testing.T) {
	a := newAuthServer(t)
	root := requestWorkspace(t, a.server.URL)
	vault := project.NewCredentials(&credentialStore{values: map[string]string{}})
	_, err := vault.TrySignIn(context.Background(), root, "staging", project.SignIn{Module: "api", Method: "POST", Path: "/auth/login"},
		map[string]any{"email": "dev@example.com", "password": "wrong-pass"}, false)
	if err == nil || !strings.Contains(err.Error(), "401") || !strings.Contains(err.Error(), "Wrong email or password") {
		t.Fatalf("err = %v", err)
	}
	if status, _ := vault.SignInStatus(root, "staging"); status.SetUp || status.SignedIn {
		t.Fatalf("failed sign-in saved state: %+v", status)
	}
}

func TestSignInRefreshesOn401AndSendsAgain(t *testing.T) {
	a := newAuthServer(t)
	root := requestWorkspace(t, a.server.URL)
	vault := project.NewCredentials(&credentialStore{values: map[string]string{}})
	signedIn(t, a, root, vault, project.SignIn{Refresh: &project.SignInRefresh{Method: "POST", Path: "/auth/refresh", Field: "refreshToken"}, Renew: allRules}, false)
	a.expire()
	result, err := project.Send(context.Background(), root, "staging", getItems, project.SendOptions{Credentials: vault})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != 200 || result.SignIn == nil || result.SignIn.Renewed != "refreshed" {
		t.Fatalf("not refreshed: %+v", result)
	}
	if a.count("POST /auth/refresh") != 1 || a.count("GET /items") != 2 {
		t.Fatalf("refresh %d, items %d", a.count("POST /auth/refresh"), a.count("GET /items"))
	}
	page, err := project.History(root, "", 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].Response.Status != 200 {
		t.Fatalf("history should keep only the final exchange: %+v", page.Items)
	}
	// The rotated refresh token replaced the old one.
	a.expire()
	if result, err = project.Send(context.Background(), root, "staging", getItems, project.SendOptions{Credentials: vault}); err != nil || result.SignIn.Renewed != "refreshed" {
		t.Fatalf("second refresh: %+v %v", result, err)
	}
}

func TestSignInAgainWhenRefreshFails(t *testing.T) {
	a := newAuthServer(t)
	root := requestWorkspace(t, a.server.URL)
	vault := project.NewCredentials(&credentialStore{values: map[string]string{}})
	signedIn(t, a, root, vault, project.SignIn{Refresh: &project.SignInRefresh{Method: "POST", Path: "/auth/refresh", Field: "refreshToken"}, Renew: allRules}, false)
	a.expire()
	a.with(func() { a.failRefresh = true })
	result, err := project.Send(context.Background(), root, "staging", getItems, project.SendOptions{Credentials: vault})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != 200 || result.SignIn.Renewed != "signed-in" || a.count("POST /auth/login") != 2 {
		t.Fatalf("did not sign in again: %+v %v", result, a.calls)
	}
}

func TestSignInRefreshesBeforeItExpires(t *testing.T) {
	a := newAuthServer(t)
	a.with(func() { a.expires = 5 })
	root := requestWorkspace(t, a.server.URL)
	vault := project.NewCredentials(&credentialStore{values: map[string]string{}})
	signedIn(t, a, root, vault, project.SignIn{Refresh: &project.SignInRefresh{Method: "POST", Path: "/auth/refresh", Field: "refreshToken"}, Renew: allRules}, false)
	result, err := project.Send(context.Background(), root, "staging", getItems, project.SendOptions{Credentials: vault})
	if err != nil {
		t.Fatal(err)
	}
	if result.SignIn.Renewed != "refreshed" || a.count("GET /items") != 1 || a.sent()[0] != "Bearer access-token-2" {
		t.Fatalf("did not refresh first: %+v %v", result.SignIn, a.sent())
	}
}

func TestSignInRulesCanBeTurnedOff(t *testing.T) {
	a := newAuthServer(t)
	root := requestWorkspace(t, a.server.URL)
	vault := project.NewCredentials(&credentialStore{values: map[string]string{}})
	signedIn(t, a, root, vault, project.SignIn{Refresh: &project.SignInRefresh{Method: "POST", Path: "/auth/refresh", Field: "refreshToken"}}, false)
	a.expire()
	result, _ := project.Send(context.Background(), root, "staging", getItems, project.SendOptions{Credentials: vault})
	if result.Status != 401 || result.SignIn == nil || result.SignIn.Problem == "" || a.count("POST /auth/refresh") != 0 || a.count("POST /auth/login") != 1 {
		t.Fatalf("renewed with rules off: %+v", result.SignIn)
	}
}

func TestSignInStaysWithTheAddressItWasMadeFor(t *testing.T) {
	a := newAuthServer(t)
	root := requestWorkspace(t, a.server.URL)
	vault := project.NewCredentials(&credentialStore{values: map[string]string{}})
	signedIn(t, a, root, vault, project.SignIn{Refresh: &project.SignInRefresh{Method: "POST", Path: "/auth/refresh", Field: "refreshToken"}, Renew: allRules}, false)
	var seen []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.URL.Path+" "+r.Header.Get("Authorization"))
		w.WriteHeader(401)
	}))
	defer other.Close()
	s, _ := project.Load(root)
	e, _ := s.Resolve("staging")
	e.BaseURLs["api"] = other.URL
	if err := project.SaveEnvironment(root, e.Environment, e.Revision, false, false); err != nil {
		t.Fatal(err)
	}
	project.Send(context.Background(), root, "staging", getItems, project.SendOptions{Credentials: vault, Interactive: true})
	for _, s := range seen {
		if strings.Contains(s, "Bearer") || strings.HasPrefix(s, "/auth/") {
			t.Fatalf("moved address received sign-in values: %v", seen)
		}
	}
	if status, _ := vault.SignInStatus(root, "staging"); !status.Moved || status.SignedIn {
		t.Fatalf("status = %+v", status)
	}
}

func TestSignOutStopsSendingTheToken(t *testing.T) {
	a := newAuthServer(t)
	root := requestWorkspace(t, a.server.URL)
	store := &credentialStore{values: map[string]string{}}
	vault := project.NewCredentials(store)
	signedIn(t, a, root, vault, project.SignIn{Renew: allRules}, false)
	if err := vault.SignOut(root, "staging"); err != nil {
		t.Fatal(err)
	}
	project.Send(context.Background(), root, "staging", getItems, project.SendOptions{Credentials: vault})
	if sent := a.sent(); sent[len(sent)-1] != "" || a.count("POST /auth/login") != 1 {
		t.Fatalf("signed out but sent %v", sent)
	}
	for _, v := range store.values {
		if strings.HasPrefix(v, "access-token") || strings.HasPrefix(v, "refresh-token") {
			t.Fatal("sign-out kept a token in the keychain")
		}
	}
	if _, err := vault.SignInAgain(context.Background(), root, "staging", true); err != nil {
		t.Fatal(err)
	}
	if result, _ := project.Send(context.Background(), root, "staging", getItems, project.SendOptions{Credentials: vault}); result.Status != 200 {
		t.Fatalf("sign in again: %+v", result)
	}
	if err := vault.RemoveSignIn(root, "staging"); err != nil {
		t.Fatal(err)
	}
	if len(store.values) != 0 {
		t.Fatalf("removing sign-in kept values: %v", store.values)
	}
	if status, _ := vault.SignInStatus(root, "staging"); status.SetUp {
		t.Fatal("sign-in still set up")
	}
}

func TestSessionOnlySignInIsNotKeptOrShared(t *testing.T) {
	a := newAuthServer(t)
	root := requestWorkspace(t, a.server.URL)
	store := &credentialStore{values: map[string]string{}}
	vault := project.NewCredentials(store)
	signedIn(t, a, root, vault, project.SignIn{Renew: allRules}, true)
	if len(store.values) != 0 {
		t.Fatalf("session-only sign-in wrote the keychain: %v", store.values)
	}
	if result, _ := project.Send(context.Background(), root, "staging", getItems, project.SendOptions{Credentials: vault}); result.Status != 200 {
		t.Fatalf("session sign-in not used: %+v", result)
	}
	cli := project.NewCredentials(store)
	if status, _ := cli.SignInStatus(root, "staging"); status.SignedIn || !status.SessionOnly {
		t.Fatalf("another process sees the session sign-in: %+v", status)
	}
}

func TestRequestThatSetsTheHeaderKeepsItsOwn(t *testing.T) {
	var got []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/login" {
			io.WriteString(w, `{"token":"session-value-1"}`)
			return
		}
		got = append(got, r.Header.Get("X-Session"))
	}))
	defer server.Close()
	root := requestWorkspace(t, server.URL)
	vault := project.NewCredentials(&credentialStore{values: map[string]string{}})
	attempt, err := vault.TrySignIn(context.Background(), root, "staging", project.SignIn{Module: "api", Method: "POST", Path: "/auth/login"}, map[string]any{"user": "dev"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.FinishSignIn(root, attempt, project.SignIn{AccessToken: attempt.AccessToken, Header: "X-Session"}); err != nil {
		t.Fatal(err)
	}
	project.Send(context.Background(), root, "staging", getItems, project.SendOptions{Credentials: vault})
	own := getItems
	own.Headers = []project.RequestField{{Name: "X-Session", Value: "mine"}}
	project.Send(context.Background(), root, "staging", own, project.SendOptions{Credentials: vault})
	if len(got) != 2 || got[0] != "session-value-1" || got[1] != "mine" {
		t.Fatalf("headers = %v", got)
	}
}

func TestSignInFindsNestedTokensAndJWTExpiry(t *testing.T) {
	a := newAuthServer(t)
	exp := time.Now().Add(time.Hour).Unix()
	jwt := func(n int) string {
		claims, _ := json.Marshal(map[string]any{"exp": exp, "n": n})
		return "eyJhbGciOiJIUzI1NiJ9." + base64.RawURLEncoding.EncodeToString(claims) + ".signature"
	}
	a.with(func() {
		a.body = func(access, refresh string) map[string]any {
			a.valid = jwt(a.issued)
			return map[string]any{"data": map[string]any{"tokens": map[string]any{"access_token": a.valid, "refresh_token": refresh}}, "token_type": "Bearer"}
		}
	})
	root := requestWorkspace(t, a.server.URL)
	vault := project.NewCredentials(&credentialStore{values: map[string]string{}})
	attempt, err := vault.TrySignIn(context.Background(), root, "staging", project.SignIn{Module: "api", Method: "POST", Path: "/auth/login"},
		map[string]any{"email": "dev@example.com", "password": "pass-word-1"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if attempt.AccessToken != "/data/tokens/access_token" || attempt.RefreshToken != "/data/tokens/refresh_token" {
		t.Fatalf("nested tokens not found: %+v", attempt)
	}
	names := map[string]string{}
	for _, f := range attempt.Fields {
		names[f.Name] = f.Preview
	}
	if names["token_type"] != "Bearer" || strings.Contains(names["data.tokens.access_token"], "eyJ") {
		t.Fatalf("field previews = %v", names)
	}
	if err := vault.FinishSignIn(root, attempt, project.SignIn{AccessToken: attempt.AccessToken, RefreshToken: attempt.RefreshToken}); err != nil {
		t.Fatal(err)
	}
	status, _ := vault.SignInStatus(root, "staging")
	if status.ExpiresAt == nil || status.ExpiresAt.Unix() != exp {
		t.Fatalf("JWT expiry not read: %+v", status)
	}
}

func TestSignInResponseIsHiddenWhenSentByHand(t *testing.T) {
	a := newAuthServer(t)
	root := requestWorkspace(t, a.server.URL)
	vault := project.NewCredentials(&credentialStore{values: map[string]string{}})
	signedIn(t, a, root, vault, project.SignIn{Renew: allRules}, false)
	d := project.RequestDraft{Module: "api", Method: "POST", URL: "/auth/login", BodyType: "json", Body: `{"email":"dev@example.com","password":"pass-word-1"}`}
	result, _ := project.Send(context.Background(), root, "staging", d, project.SendOptions{Credentials: vault})
	if strings.Contains(result.Body, "access-token-2") || strings.Contains(result.Body, "refresh-token-2") || !strings.Contains(result.Body, "REDACTED") {
		t.Fatalf("sign-in response shown: %s", result.Body)
	}
}

func TestScenarioStepsUseTheSignInAndKeepItRenewed(t *testing.T) {
	a := newAuthServer(t)
	root := requestWorkspace(t, a.server.URL)
	store := &credentialStore{values: map[string]string{}}
	vault := project.NewCredentials(store)
	signedIn(t, a, root, vault, project.SignIn{Refresh: &project.SignInRefresh{Method: "POST", Path: "/auth/refresh", Field: "refreshToken"}, Renew: allRules}, true)
	items := scenarioCase(t, root, "/items")
	s, err := project.SaveScenario(root, project.Scenario{ID: uuid.NewString(), Name: "List", Steps: []project.ScenarioStep{{ID: "list", CaseID: items.ID}, {ID: "again", CaseID: items.ID}}}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	a.expire()
	report, err := project.RunScenario(context.Background(), root, "staging", s.ID, project.ScenarioOptions{SendOptions: project.SendOptions{Credentials: vault}})
	if err != nil || !report.Successful || a.count("POST /auth/refresh") != 1 {
		t.Fatalf("%+v %v", report, err)
	}
	// A session-only token renewed during a run stays for the next send.
	if result, _ := project.Send(context.Background(), root, "staging", getItems, project.SendOptions{Credentials: vault}); result.Status != 200 || a.count("POST /auth/refresh") != 1 {
		t.Fatalf("renewed token lost after the run: %+v", result.SignIn)
	}
}

// guestServer hands out a session for a bare POST /auth/temporary and serves
// other routes to the newest session as a bearer token. It records each
// sign-in's body and content type.
type guestServer struct {
	mu            sync.Mutex
	server        *httptest.Server
	issued        int
	valid         string
	bodies, types []string
	// method, when set, is the only method the sign-in answers; others get
	// a 404, as a router without that route would.
	method  string
	methods []string
}

func newGuestServer(t *testing.T) *guestServer {
	g := &guestServer{}
	g.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		defer g.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/auth/temporary" {
			g.methods = append(g.methods, r.Method)
			if g.method != "" && r.Method != g.method {
				w.WriteHeader(404)
				return
			}
			b, _ := io.ReadAll(r.Body)
			g.bodies, g.types = append(g.bodies, string(b)), append(g.types, r.Header.Get("Content-Type"))
			g.issued++
			g.valid = fmt.Sprintf("session-%d", g.issued)
			json.NewEncoder(w).Encode(map[string]any{"session": g.valid, "user": "guest"})
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+g.valid {
			w.WriteHeader(401)
			return
		}
		io.WriteString(w, `{"items":[]}`)
	}))
	t.Cleanup(g.server.Close)
	return g
}

func TestSignInWithoutDetailsSendsNoBodyAndKeepsTheSession(t *testing.T) {
	g := newGuestServer(t)
	root := requestWorkspace(t, g.server.URL)
	vault := project.NewCredentials(&credentialStore{values: map[string]string{}})
	attempt, err := vault.TrySignIn(context.Background(), root, "staging", project.SignIn{Module: "api", Method: "POST", Path: "/auth/temporary"}, map[string]any{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if attempt.AccessToken != "/session" {
		t.Fatalf("session not found as the token: %+v", attempt)
	}
	if err := vault.FinishSignIn(root, attempt, project.SignIn{AccessToken: attempt.AccessToken, Renew: allRules}); err != nil {
		t.Fatal(err)
	}
	if status, _ := vault.SignInStatus(root, "staging"); !status.SignedIn || !status.Details {
		t.Fatalf("status = %+v", status)
	}
	result, err := project.Send(context.Background(), root, "staging", getItems, project.SendOptions{Credentials: vault})
	if err != nil || result.Status != 200 {
		t.Fatalf("session not sent: %+v %v", result, err)
	}
	g.mu.Lock()
	g.valid = "expired"
	g.mu.Unlock()
	result, err = project.Send(context.Background(), root, "staging", getItems, project.SendOptions{Credentials: vault})
	if err != nil || result.Status != 200 || result.SignIn == nil || result.SignIn.Renewed != "signed-in" {
		t.Fatalf("did not sign in again: %+v %v", result, err)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.bodies) != 2 {
		t.Fatalf("sign-ins = %d", len(g.bodies))
	}
	for i := range g.bodies {
		if g.bodies[i] != "" || g.types[i] != "" {
			t.Fatalf("sign-in %d sent body %q with type %q", i+1, g.bodies[i], g.types[i])
		}
	}
}

func TestSignInWithGETSendsNoDetails(t *testing.T) {
	g := newGuestServer(t)
	g.mu.Lock()
	g.method = "GET"
	g.mu.Unlock()
	root := requestWorkspace(t, g.server.URL)
	vault := project.NewCredentials(&credentialStore{values: map[string]string{}})
	cfg := project.SignIn{Module: "api", Method: "GET", Path: "/auth/temporary"}
	if _, err := vault.TrySignIn(context.Background(), root, "staging", cfg, map[string]any{"user": "guest"}, false); err == nil || !strings.Contains(err.Error(), "GET sign-in sends no details") {
		t.Fatalf("details sent with a GET: %v", err)
	}
	attempt, err := vault.TrySignIn(context.Background(), root, "staging", cfg, map[string]any{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.FinishSignIn(root, attempt, project.SignIn{AccessToken: attempt.AccessToken, Renew: allRules}); err != nil {
		t.Fatal(err)
	}
	g.mu.Lock()
	g.valid = "expired"
	g.mu.Unlock()
	result, err := project.Send(context.Background(), root, "staging", getItems, project.SendOptions{Credentials: vault})
	if err != nil || result.Status != 200 || result.SignIn == nil || result.SignIn.Renewed != "signed-in" {
		t.Fatalf("did not sign in again: %+v %v", result, err)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if strings.Join(g.methods, " ") != "GET GET" {
		t.Fatalf("sign-in methods = %v", g.methods)
	}
}
