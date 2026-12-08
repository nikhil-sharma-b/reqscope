package cli_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/nikhil-sharma-b/reqscope/internal/cli"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

func TestCLISendFollowsTheAuthChoices(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	var mu sync.Mutex
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, r.URL.Path+" "+r.Header.Get("Authorization"))
	}))
	defer server.Close()
	root := t.TempDir()
	if _, err := project.Init(root, "Auth", false); err != nil {
		t.Fatal(err)
	}
	doc := filepath.Join(t.TempDir(), "pets.json")
	os.WriteFile(doc, []byte(`{"openapi":"3.0.3","info":{"title":"Pets","version":"1"},"paths":{"/pets":{"get":{"responses":{"200":{"description":"OK"}}}},"/orders":{"get":{"responses":{"200":{"description":"OK"}}}}}}`), 0600)
	spec, err := project.ImportSpecification(root, doc, false)
	if err != nil {
		t.Fatal(err)
	}
	snap, _ := project.Load(root)
	e, _ := snap.Resolve("staging")
	e.BaseURLs[spec.ModuleID] = server.URL
	if err := project.SaveEnvironment(root, e.Environment, e.Revision, false, false); err != nil {
		t.Fatal(err)
	}
	store := &protectedStore{values: map[string]string{}}
	if err := project.NewCredentials(store).Save(root, "staging", project.CredentialBinding{Name: "api-token", Kind: "bearer", Module: spec.ModuleID, Destination: server.URL, In: "header", Field: "Authorization"}, "cli-token-value", false); err != nil {
		t.Fatal(err)
	}
	review, _ := project.ReviewAccess(root, "staging")
	if err := project.ApproveAccess(root, review); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, ep := range spec.Endpoints {
		ids[ep.Path] = ep.ID
	}
	if err := project.SetEndpointAuth(root, spec.ModuleID, "GET", "/orders", project.AuthNone); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/pets", "/orders"} {
		var out, diag bytes.Buffer
		input := `{"endpointId":"` + ids[path] + `"}`
		code := cli.RunWithCredentials([]string{"request", "send", "--env", "staging", "--input", "-", "--project", root, "--output", "json"}, strings.NewReader(input), &out, &diag, project.NewCredentials(store))
		if code != 0 || strings.Contains(out.String()+diag.String(), "cli-token-value") {
			t.Fatalf("%s: %d %s %s", path, code, out.String(), diag.String())
		}
	}
	if got := strings.Join(seen, ","); got != "/pets Bearer cli-token-value,/orders " {
		t.Fatalf("requests carried %s", got)
	}
}
