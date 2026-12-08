package project_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

// authLog is an API that records the auth each request carried.
type authLog struct {
	mu     sync.Mutex
	server *httptest.Server
	seen   []string
}

func newAuthLog(t *testing.T) *authLog {
	l := &authLog{}
	l.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/auth/login") {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"accessToken":"signed-in-token"}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/bounce") {
			l.seen = append(l.seen, r.URL.Path+" redirected")
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
			return
		}
		auth := r.Header.Get("Authorization")
		if key := r.Header.Get("X-API-Key"); key != "" {
			auth = "key " + key
		}
		if key := r.URL.Query().Get("api_key"); key != "" {
			auth = "query " + key
		}
		l.seen = append(l.seen, r.URL.Path+" "+auth)
	}))
	t.Cleanup(l.server.Close)
	return l
}

func (l *authLog) take() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.seen
	l.seen = nil
	return out
}

// saveCredential keeps a credential for the whole API and allows the CLI
// again, since saving one revokes it.
func saveCredential(t *testing.T, root string, vault *project.Credentials, b project.CredentialBinding, value string) {
	t.Helper()
	if err := vault.Save(root, "staging", b, value, false); err != nil {
		t.Fatal(err)
	}
	r, err := project.ReviewAccess(root, "staging")
	if err != nil {
		t.Fatal(err)
	}
	if err := project.ApproveAccess(root, r); err != nil {
		t.Fatal(err)
	}
}

func sendAll(t *testing.T, root string, vault *project.Credentials, drafts ...project.RequestDraft) {
	t.Helper()
	for _, d := range drafts {
		if _, err := project.Send(context.Background(), root, "staging", d, project.SendOptions{Credentials: vault}); err != nil {
			t.Fatalf("%s %s: %v", d.Method, d.URL, err)
		}
	}
}

func get(path string) project.RequestDraft {
	return project.RequestDraft{Module: "api", Method: "GET", URL: path}
}

func wantSeen(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("requests carried:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestCredentialIsSentWithEveryRequestToItsAPI(t *testing.T) {
	api := newAuthLog(t)
	root := requestWorkspace(t, api.server.URL+"/v2")
	vault := project.NewCredentials(&credentialStore{values: map[string]string{}})
	saveCredential(t, root, vault, project.CredentialBinding{Name: "api-token", Kind: "bearer", Module: "api", Destination: api.server.URL + "/v2", In: "header", Field: "Authorization"}, "token-value-1")
	sendAll(t, root, vault, get("/pets"), get("/pets/42/photos"))
	wantSeen(t, api.take(), "/v2/pets Bearer token-value-1", "/v2/pets/42/photos Bearer token-value-1")
}

// signInTo sets up the environment's sign-in with the API's login.
func signInTo(t *testing.T, root string, vault *project.Credentials) {
	t.Helper()
	attempt, err := vault.TrySignIn(context.Background(), root, "staging", project.SignIn{Module: "api", Method: "POST", Path: "/auth/login"}, map[string]any{"user": "dev"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.FinishSignIn(root, attempt, project.SignIn{AccessToken: attempt.AccessToken}); err != nil {
		t.Fatal(err)
	}
}

func TestEnvironmentChoosesTheAuthForEveryRequest(t *testing.T) {
	api := newAuthLog(t)
	root := requestWorkspace(t, api.server.URL+"/v2")
	vault := project.NewCredentials(&credentialStore{values: map[string]string{}})
	signInTo(t, root, vault)
	saveCredential(t, root, vault, project.CredentialBinding{Name: "api-key", Kind: "api-key", Module: "api", Destination: api.server.URL + "/v2", In: "header", Field: "X-API-Key"}, "key-value-1")
	api.take()
	sendAll(t, root, vault, get("/pets"))
	wantSeen(t, api.take(), "/v2/pets Bearer signed-in-token")
	if err := project.SetEnvironmentAuth(root, "staging", "api", project.AuthSecret("api-key")); err != nil {
		t.Fatal(err)
	}
	sendAll(t, root, vault, get("/pets"))
	wantSeen(t, api.take(), "/v2/pets key key-value-1")
	if err := project.SetEnvironmentAuth(root, "staging", "api", project.AuthNone); err != nil {
		t.Fatal(err)
	}
	sendAll(t, root, vault, get("/pets"))
	wantSeen(t, api.take(), "/v2/pets ")
	if err := project.SetEnvironmentAuth(root, "staging", "api", project.AuthSecret("unknown")); err == nil {
		t.Fatal("chose a credential the environment does not have")
	}
}

// petsWorkspace imports a small pet store with one public endpoint and
// points staging at url.
func petsWorkspace(t *testing.T, url string) (string, project.Specification) {
	t.Helper()
	root := requestWorkspace(t, url)
	path := filepath.Join(t.TempDir(), "pets.json")
	doc := `{"openapi":"3.0.3","info":{"title":"Pets","version":"1"},"paths":{
		"/pets":{"get":{"responses":{"200":{"description":"OK"}}}},
		"/pets/{petId}":{"get":{"parameters":[{"name":"petId","in":"path","required":true,"schema":{"type":"string"}}],"responses":{"200":{"description":"OK"}}}},
		"/store/orders":{"get":{"responses":{"200":{"description":"OK"}}}},
		"/user/login":{"get":{"security":[],"responses":{"200":{"description":"OK"}}}}}}`
	if err := os.WriteFile(path, []byte(doc), 0600); err != nil {
		t.Fatal(err)
	}
	spec, err := project.ImportSpecification(root, path, false)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := project.Load(root)
	e, _ := s.Resolve("staging")
	e.BaseURLs[spec.ModuleID] = url
	if err := project.SaveEnvironment(root, e.Environment, e.Revision, false, false); err != nil {
		t.Fatal(err)
	}
	r, _ := project.ReviewAccess(root, "staging")
	if err := project.ApproveAccess(root, r); err != nil {
		t.Fatal(err)
	}
	return root, spec
}

// endpoint is a request filled in from the contract for method and path.
func endpoint(t *testing.T, spec project.Specification, method, path string, inputs map[string]string) project.RequestDraft {
	t.Helper()
	for _, ep := range spec.Endpoints {
		if ep.Method == method && ep.Path == path {
			return project.RequestDraft{EndpointID: ep.ID, Path: inputs}
		}
	}
	t.Fatalf("no endpoint %s %s", method, path)
	return project.RequestDraft{}
}

func TestEndpointCanChooseItsOwnAuth(t *testing.T) {
	api := newAuthLog(t)
	root, spec := petsWorkspace(t, api.server.URL+"/v2")
	vault := project.NewCredentials(&credentialStore{values: map[string]string{}})
	module := spec.ModuleID
	saveCredential(t, root, vault, project.CredentialBinding{Name: "api-token", Kind: "bearer", Module: module, Destination: api.server.URL + "/v2", In: "header", Field: "Authorization"}, "token-value-1")
	saveCredential(t, root, vault, project.CredentialBinding{Name: "admin-key", Kind: "api-key", Module: module, Destination: api.server.URL + "/v2", In: "header", Field: "X-API-Key"}, "admin-value-1")
	if err := project.SetEnvironmentAuth(root, "staging", module, project.AuthSecret("api-token")); err != nil {
		t.Fatal(err)
	}
	for path, use := range map[string]string{"/pets": project.AuthNone, "/pets/{petId}": project.AuthSecret("admin-key")} {
		if err := project.SetEndpointAuth(root, module, "GET", path, use); err != nil {
			t.Fatal(err)
		}
	}
	pets, pet, orders := endpoint(t, spec, "GET", "/pets", nil), endpoint(t, spec, "GET", "/pets/{petId}", map[string]string{"petId": "42"}), endpoint(t, spec, "GET", "/store/orders", nil)
	sendAll(t, root, vault, pets, pet, orders)
	wantSeen(t, api.take(), "/v2/pets ", "/v2/pets/42 key admin-value-1", "/v2/store/orders Bearer token-value-1")
	if err := project.SetEndpointAuth(root, module, "GET", "/pets", ""); err != nil {
		t.Fatal(err)
	}
	sendAll(t, root, vault, pets)
	wantSeen(t, api.take(), "/v2/pets Bearer token-value-1")
}

func TestSavedRequestCanChooseItsOwnAuth(t *testing.T) {
	api := newAuthLog(t)
	root, spec := petsWorkspace(t, api.server.URL+"/v2")
	vault := project.NewCredentials(&credentialStore{values: map[string]string{}})
	saveCredential(t, root, vault, project.CredentialBinding{Name: "api-token", Kind: "bearer", Module: spec.ModuleID, Destination: api.server.URL + "/v2", In: "header", Field: "Authorization"}, "token-value-1")
	without := endpoint(t, spec, "GET", "/pets", nil)
	without.Auth = project.AuthNone
	for name, d := range map[string]project.RequestDraft{"without a token": without, "with the token": endpoint(t, spec, "GET", "/pets", nil)} {
		if _, err := project.SaveCase(root, project.Case{ID: uuid.NewString(), Name: name, Request: d}, "", false); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"without a token", "with the token"} {
		if _, err := project.SendCase(context.Background(), root, "staging", name, nil, project.SendOptions{Credentials: vault}); err != nil {
			t.Fatal(err)
		}
	}
	wantSeen(t, api.take(), "/v2/pets ", "/v2/pets Bearer token-value-1")
	page, err := project.History(root, "", 2, 0)
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("history: %+v, %v", page, err)
	}
	// Newest first: the request with the token, then the one without.
	for i, want := range []string{"", project.AuthNone} {
		run, err := project.GetRun(root, page.Items[i].ID)
		if err != nil {
			t.Fatal(err)
		}
		if d, _, err := run.ReopenDraft(root); err != nil || d.Auth != want {
			t.Fatalf("run %d reopened with auth %q, want %q (%v)", i, d.Auth, want, err)
		}
	}
	bad := endpoint(t, spec, "GET", "/pets", nil)
	bad.Auth = "everything"
	if _, err := project.SaveCase(root, project.Case{ID: uuid.NewString(), Name: "bad", Request: bad}, "", false); err == nil {
		t.Fatal("saved an auth choice that means nothing")
	}
}

func TestPublicEndpointsSendNoAuthUntilChosen(t *testing.T) {
	api := newAuthLog(t)
	root, spec := petsWorkspace(t, api.server.URL+"/v2")
	vault := project.NewCredentials(&credentialStore{values: map[string]string{}})
	saveCredential(t, root, vault, project.CredentialBinding{Name: "api-token", Kind: "bearer", Module: spec.ModuleID, Destination: api.server.URL + "/v2", In: "header", Field: "Authorization"}, "token-value-1")
	login := endpoint(t, spec, "GET", "/user/login", nil)
	sendAll(t, root, vault, login)
	wantSeen(t, api.take(), "/v2/user/login ")
	if err := project.SetEndpointAuth(root, spec.ModuleID, "GET", "/user/login", project.AuthSecret("api-token")); err != nil {
		t.Fatal(err)
	}
	sendAll(t, root, vault, login)
	wantSeen(t, api.take(), "/v2/user/login Bearer token-value-1")
	if err := project.SetEndpointAuth(root, spec.ModuleID, "GET", "/user/login", project.AuthInherit); err != nil {
		t.Fatal(err)
	}
	if a, err := project.AuthFor(root, "staging", login); err != nil || a.Use != project.AuthSecret("api-token") || a.From != "environment" {
		t.Fatalf("auth = %+v, %v", a, err)
	}
	sendAll(t, root, vault, login)
	wantSeen(t, api.take(), "/v2/user/login Bearer token-value-1")
}

func TestChosenCredentialMissingFromTheEnvironmentStopsTheSend(t *testing.T) {
	api := newAuthLog(t)
	root, spec := petsWorkspace(t, api.server.URL+"/v2")
	vault := project.NewCredentials(&credentialStore{values: map[string]string{}})
	if err := project.SetEndpointAuth(root, spec.ModuleID, "GET", "/pets", project.AuthSecret("api-token")); err != nil {
		t.Fatal(err)
	}
	_, err := project.Send(context.Background(), root, "staging", endpoint(t, spec, "GET", "/pets", nil), project.SendOptions{Credentials: vault})
	var failure *project.Error
	if !errors.As(err, &failure) || failure.Missing == nil || failure.Missing.Kind != "credential" || failure.Missing.Name != "api-token" {
		t.Fatalf("err = %v", err)
	}
	wantSeen(t, api.take())
}

func TestRequestThatSetsTheFieldItselfKeepsItsOwn(t *testing.T) {
	api := newAuthLog(t)
	root := requestWorkspace(t, api.server.URL+"/v2")
	vault := project.NewCredentials(&credentialStore{values: map[string]string{}})
	saveCredential(t, root, vault, project.CredentialBinding{Name: "api-key", Kind: "api-key", Module: "api", Destination: api.server.URL + "/v2", In: "query", Field: "api_key"}, "key-value-1")
	own := get("/pets")
	own.Query = []project.RequestField{{Name: "api_key", Value: "mine"}}
	sendAll(t, root, vault, get("/pets"), own)
	wantSeen(t, api.take(), "/v2/pets query key-value-1", "/v2/pets query mine")
}

func TestCredentialSavedForOnePathKeepsItsScope(t *testing.T) {
	api := newAuthLog(t)
	root := requestWorkspace(t, api.server.URL+"/v2")
	vault := project.NewCredentials(&credentialStore{values: map[string]string{}})
	saveCredential(t, root, vault, project.CredentialBinding{Name: "spec-key", Kind: "api-key", Module: "api", Destination: api.server.URL + "/v2/openapi.json", In: "header", Field: "X-API-Key"}, "spec-value-1")
	named := get("/openapi.json")
	named.Headers = []project.RequestField{{Name: "X-API-Key", Value: "{{secret:spec-key}}"}}
	sendAll(t, root, vault, get("/pets"), named)
	wantSeen(t, api.take(), "/v2/pets ", "/v2/openapi.json key spec-value-1")
	if err := project.SetEnvironmentAuth(root, "staging", "api", project.AuthSecret("spec-key")); err == nil {
		t.Fatal("a credential for one path became the auth for every request")
	}
}

func TestCredentialStaysWithTheAddressItWasSavedFor(t *testing.T) {
	api := newAuthLog(t)
	root := requestWorkspace(t, api.server.URL+"/v2")
	vault := project.NewCredentials(&credentialStore{values: map[string]string{}})
	b := project.CredentialBinding{Name: "api-token", Kind: "bearer", Module: "api", Destination: api.server.URL + "/v2", In: "header", Field: "Authorization"}
	saveCredential(t, root, vault, b, "token-value-1")
	if err := project.SetEnvironmentAuth(root, "staging", "api", project.AuthSecret("api-token")); err != nil {
		t.Fatal(err)
	}
	s, _ := project.Load(root)
	e, _ := s.Resolve("staging")
	e.BaseURLs["api"] = api.server.URL + "/v3"
	if err := project.SaveEnvironment(root, e.Environment, e.Revision, false, false); err != nil {
		t.Fatal(err)
	}
	r, _ := project.ReviewAccess(root, "staging")
	if err := project.ApproveAccess(root, r); err != nil {
		t.Fatal(err)
	}
	_, err := project.Send(context.Background(), root, "staging", get("/pets"), project.SendOptions{Credentials: vault})
	var failure *project.Error
	if !errors.As(err, &failure) || failure.Missing == nil || failure.Missing.Kind != "credential-address" || failure.Missing.Name != "api-token" {
		t.Fatalf("sent a credential to an address it was not saved for: %v", err)
	}
	wantSeen(t, api.take())
	// Confirming the new address keeps the value and asks for CLI access again.
	if err := vault.MoveToBase(root, "staging", "api-token"); err != nil {
		t.Fatal(err)
	}
	if _, err := project.CheckCLIAccess(root, "staging", "api", ""); err == nil {
		t.Fatal("moving a credential kept the CLI grant")
	}
	r, _ = project.ReviewAccess(root, "staging")
	if err := project.ApproveAccess(root, r); err != nil {
		t.Fatal(err)
	}
	sendAll(t, root, vault, get("/pets"))
	wantSeen(t, api.take(), "/v3/pets Bearer token-value-1")
}

func TestRedirectOutsideTheAPIDoesNotCarryTheCredential(t *testing.T) {
	api := newAuthLog(t)
	root := requestWorkspace(t, api.server.URL+"/v2")
	vault := project.NewCredentials(&credentialStore{values: map[string]string{}})
	saveCredential(t, root, vault, project.CredentialBinding{Name: "api-token", Kind: "bearer", Module: "api", Destination: api.server.URL + "/v2", In: "header", Field: "Authorization"}, "token-value-1")
	if _, err := project.Send(context.Background(), root, "staging", get("/bounce"), project.SendOptions{Credentials: vault}); err == nil {
		t.Fatal("followed a redirect outside the API with the credential")
	}
	wantSeen(t, api.take(), "/v2/bounce redirected")
}

func TestAuthForSaysWhatARequestSendsAndWhereItComesFrom(t *testing.T) {
	root, spec := petsWorkspace(t, "https://pets.example.test/v2")
	vault := project.NewCredentials(&credentialStore{values: map[string]string{}})
	saveCredential(t, root, vault, project.CredentialBinding{Name: "api-token", Kind: "bearer", Module: spec.ModuleID, Destination: "https://pets.example.test/v2", In: "header", Field: "Authorization"}, "token-value-1")
	token := project.AuthSecret("api-token")
	authFor := func(d project.RequestDraft) project.RequestAuth {
		t.Helper()
		a, err := project.AuthFor(root, "staging", d)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	pets := endpoint(t, spec, "GET", "/pets", nil)
	if got, want := authFor(pets), (project.RequestAuth{Use: token, From: "environment", Endpoint: token, Environment: token}); got != want {
		t.Fatalf("inherited: %+v, want %+v", got, want)
	}
	if got, want := authFor(endpoint(t, spec, "GET", "/user/login", nil)), (project.RequestAuth{Use: project.AuthNone, From: "contract", Endpoint: project.AuthNone, Environment: token, Public: true}); got != want {
		t.Fatalf("public: %+v, want %+v", got, want)
	}
	if err := project.SetEndpointAuth(root, spec.ModuleID, "GET", "/pets", project.AuthNone); err != nil {
		t.Fatal(err)
	}
	if got, want := authFor(pets), (project.RequestAuth{Use: project.AuthNone, From: "endpoint", Endpoint: project.AuthNone, Environment: token}); got != want {
		t.Fatalf("endpoint: %+v, want %+v", got, want)
	}
	saved := pets
	saved.Auth = token
	if got, want := authFor(saved), (project.RequestAuth{Use: token, From: "request", Endpoint: project.AuthNone, Environment: token}); got != want {
		t.Fatalf("saved request: %+v, want %+v", got, want)
	}
	saved.Auth = project.AuthSecret("gone")
	if got := authFor(saved); !got.Missing {
		t.Fatalf("missing credential not noticed: %+v", got)
	}
}

func TestChosenSignInMissingFromTheEnvironmentStopsTheSend(t *testing.T) {
	api := newAuthLog(t)
	root, spec := petsWorkspace(t, api.server.URL+"/v2")
	vault := project.NewCredentials(&credentialStore{values: map[string]string{}})
	if err := project.SetEndpointAuth(root, spec.ModuleID, "GET", "/pets", project.AuthSignIn); err != nil {
		t.Fatal(err)
	}
	pets := endpoint(t, spec, "GET", "/pets", nil)
	if a, err := project.AuthFor(root, "staging", pets); err != nil || !a.Missing {
		t.Fatalf("auth = %+v, %v", a, err)
	}
	_, err := project.Send(context.Background(), root, "staging", pets, project.SendOptions{Credentials: vault})
	var failure *project.Error
	if !errors.As(err, &failure) || failure.Missing == nil || failure.Missing.Kind != "sign-in" {
		t.Fatalf("err = %v", err)
	}
	wantSeen(t, api.take())
}
