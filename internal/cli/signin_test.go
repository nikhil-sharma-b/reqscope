package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/nikhil-sharma-b/reqscope/internal/cli"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

func TestCLIUsesAndRenewsTheTUISignIn(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	var mu sync.Mutex
	issued, valid := 0, ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/login":
			issued++
			valid = "cli-access-" + string(rune('0'+issued))
			json.NewEncoder(w).Encode(map[string]string{"access_token": valid})
		default:
			if r.Header.Get("Authorization") != "Bearer "+valid {
				w.WriteHeader(401)
				return
			}
			io.WriteString(w, `{"ok":true}`)
		}
	}))
	defer server.Close()
	root := t.TempDir()
	snap, _ := project.Init(root, "Signed", false)
	e, _ := snap.Resolve("staging")
	e.BaseURLs["api"] = server.URL
	project.SaveEnvironment(root, e.Environment, e.Revision, false, false)
	store := &protectedStore{values: map[string]string{}}
	tuiVault := project.NewCredentials(store)
	attempt, err := tuiVault.TrySignIn(context.Background(), root, "staging", project.SignIn{Module: "api", Method: "POST", Path: "/login"}, map[string]any{"username": "dev", "password": "cli-pass-word"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := tuiVault.FinishSignIn(root, attempt, project.SignIn{AccessToken: attempt.AccessToken, Renew: project.SignInRenew{On401: true, SignInAgain: true}}); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (int, string) {
		var out, diag bytes.Buffer
		args = append(args, "--project", root, "--output", "json")
		code := cli.RunWithCredentials(args, strings.NewReader(`{"module":"api","method":"GET","url":"/items"}`), &out, &diag, project.NewCredentials(store))
		raw := out.String() + diag.String()
		if strings.Contains(raw, "cli-access-") || strings.Contains(raw, "cli-pass-word") {
			t.Fatalf("secret leaked: %s", raw)
		}
		return code, out.String()
	}
	if code, out := run("request", "send", "--env", "staging", "--input", "-"); code != 4 || !strings.Contains(out, "CLI destination access denied") {
		t.Fatalf("sent without a CLI grant: %d %s", code, out)
	}
	review, _ := project.ReviewAccess(root, "staging")
	project.ApproveAccess(root, review)
	if code, out := run("request", "send", "--env", "staging", "--input", "-"); code != 0 || !strings.Contains(out, `"status":200`) || !strings.Contains(out, `"sent":true`) {
		t.Fatalf("CLI send did not use the sign-in: %d %s", code, out)
	}
	mu.Lock()
	valid = "expired"
	mu.Unlock()
	if code, out := run("request", "send", "--env", "staging", "--input", "-"); code != 0 || !strings.Contains(out, `"renewed":"signed-in"`) {
		t.Fatalf("CLI send did not renew: %d %s", code, out)
	}
	if code, out := run("signin", "status", "--env", "staging"); code != 0 || !strings.Contains(out, `"signedIn":true`) {
		t.Fatalf("status %d %s", code, out)
	}
	if code, out := run("signin", "out", "--env", "staging"); code != 0 || !strings.Contains(out, `"signedIn":false`) {
		t.Fatalf("sign out %d %s", code, out)
	}
	if code, out := run("signin", "run", "--env", "staging"); code != 0 || !strings.Contains(out, `"signedIn":true`) {
		t.Fatalf("sign in %d %s", code, out)
	}
	if code, out := run("signin", "setup", "--env", "staging"); code != 4 || !strings.Contains(out, "interactively in the TUI") {
		t.Fatalf("setup exposed %d %s", code, out)
	}
}
