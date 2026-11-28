package project_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

func TestApprovedOriginIsInteractiveAndPerEnvironment(t *testing.T) {
	home := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer home.Close()
	calls := 0
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++ }))
	defer other.Close()
	root := requestWorkspace(t, home.URL)
	d := project.RequestDraft{Module: "api", Method: "GET", URL: other.URL + "/pets"}

	_, err := project.Send(context.Background(), root, "staging", d, project.SendOptions{Interactive: true})
	var pe *project.Error
	if !errors.As(err, &pe) || pe.Missing == nil || pe.Missing.Kind != "origin" || pe.Missing.Name != other.URL || calls != 0 {
		t.Fatalf("unapproved origin: %v %+v calls=%d", err, pe, calls)
	}
	if err := project.ApproveOrigin(root, "staging", other.URL+"/anything?x=1"); err != nil {
		t.Fatal(err)
	}
	if _, err := project.Send(context.Background(), root, "staging", d, project.SendOptions{Interactive: true}); err != nil || calls != 1 {
		t.Fatalf("approved origin: %v calls=%d", err, calls)
	}
	// Approving keeps the CLI's grant for the base URL, which never covers approved origins.
	if _, err := project.Send(context.Background(), root, "staging", project.RequestDraft{Module: "api", Method: "GET", URL: "/"}, project.SendOptions{}); err != nil {
		t.Fatalf("approval revoked the CLI grant: %v", err)
	}
	if _, err := project.Send(context.Background(), root, "staging", d, project.SendOptions{}); err == nil || calls != 1 {
		t.Fatalf("CLI reached an approved origin: %v", err)
	}
	s, _ := project.Load(root)
	prod, _ := s.Resolve("production")
	if len(prod.ApprovedOrigins) != 0 {
		t.Fatalf("production approves %v", prod.ApprovedOrigins)
	}
	prod.ApprovedOrigins = []string{"https://example.test/path"}
	if err := project.ValidateEnvironment(prod.Environment); err == nil {
		t.Fatal("an approved origin with a path was accepted")
	}
}

func TestMissingVariableIsNamed(t *testing.T) {
	root := requestWorkspace(t, "http://127.0.0.1:1")
	_, err := project.PrepareRequest(root, "staging", project.RequestDraft{Module: "api", Method: "GET", URL: "/pets/{{tenantId}}"}, true)
	var pe *project.Error
	if !errors.As(err, &pe) || pe.Missing == nil || *pe.Missing != (project.Missing{Kind: "variable", Name: "tenantId"}) {
		t.Fatalf("%v %+v", err, pe)
	}
}

func TestResponseHoldingASecretIsRedactedAndNotStored(t *testing.T) {
	const token = "returned-secret-value-91"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"items":[{"echo":"`+r.Header.Get("X-Key")+`"}]}`)
	}))
	defer server.Close()
	root := requestWorkspace(t, server.URL)
	vault := project.NewCredentials(nil)
	b := project.CredentialBinding{Name: "api-key", Kind: "api-key", Module: "api", Destination: server.URL + "/*", In: "header", Field: "X-Key"}
	if err := vault.Save(root, "staging", b, token, true); err != nil {
		t.Fatal(err)
	}
	d := project.RequestDraft{Module: "api", Method: "GET", URL: "/echo", Headers: []project.RequestField{{Name: "X-Key", Value: "{{secret:api-key}}"}}}
	result, err := project.Send(context.Background(), root, "staging", d, project.SendOptions{Interactive: true, Credentials: vault})
	if err != nil {
		t.Fatal(err)
	}
	leak := result.SecretInResponse
	if leak == nil || leak.Name != "api-key" || leak.Location != "the body at $.items[0].echo" || result.RunID != "" {
		t.Fatalf("%+v %+v", leak, result)
	}
	page, err := project.History(root, "", 10, 0)
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("history kept %d runs: %v", len(page.Items), err)
	}
}
