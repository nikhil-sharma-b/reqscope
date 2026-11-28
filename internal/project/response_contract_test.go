package project_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

func petEndpoint() *project.Endpoint {
	pet := map[string]any{"type": "object", "required": []any{"id", "name"}, "properties": map[string]any{
		"id": map[string]any{"type": "integer", "minimum": 1}, "name": map[string]any{"type": "string", "maxLength": 20},
		"status": map[string]any{"type": "string", "enum": []any{"available", "sold"}}}}
	errSchema := map[string]any{"type": "object", "properties": map[string]any{"code": map[string]any{"type": "integer"}, "message": map[string]any{"type": "string"}}}
	jsonOf := func(s any) map[string]any {
		return map[string]any{"application/json": map[string]any{"schema": s}}
	}
	return &project.Endpoint{ID: "ep", Method: "GET", Path: "/pets/{petId}", Operation: map[string]any{"responses": map[string]any{
		"200": map[string]any{"description": "OK", "content": jsonOf(pet)},
		"204": map[string]any{"description": "Deleted"},
		"404": map[string]any{"description": "Pet not found", "content": jsonOf(errSchema)},
		"5XX": map[string]any{"description": "Server error", "content": jsonOf(errSchema)},
	}}}
}

func exchange(status int, contentType, body string) project.Exchange {
	h := http.Header{}
	if contentType != "" {
		h.Set("Content-Type", contentType)
	}
	return project.Exchange{Transport: "completed", Status: status, Headers: h, Body: body, RetainedBytes: len(body)}
}

func checkNames(r *project.ContractResult) string {
	var names []string
	for _, c := range r.Checks {
		names = append(names, c.Name+"="+c.Outcome)
	}
	return strings.Join(names, ", ")
}

func TestContractChecksPassingResponses(t *testing.T) {
	ep := petEndpoint()
	r := project.CheckResponseContract(ep, exchange(200, "application/json; charset=utf-8", `{"id":42,"name":"Biscuit","status":"available"}`))
	if !r.Documented || checkNames(r) != "status=passed, content type=passed, body=passed" || len(r.NotValidated) != 0 {
		t.Fatalf("%+v", r)
	}
	r = project.CheckResponseContract(ep, exchange(204, "", ""))
	if checkNames(r) != "status=passed, no body=passed" {
		t.Fatalf("204: %+v", r)
	}
	r = project.CheckResponseContract(ep, exchange(404, "application/json", `{"code":404,"message":"Pet not found"}`))
	if !r.Documented || r.Description != "Pet not found" || checkNames(r) != "status=passed, content type=passed, body=passed" {
		t.Fatalf("404: %+v", r)
	}
	if project.CheckResponseContract(nil, exchange(200, "", "")) != nil {
		t.Fatal("a request without a contract has no contract result")
	}
}

func TestContractChecksNameTheMismatch(t *testing.T) {
	ep := petEndpoint()
	r := project.CheckResponseContract(ep, exchange(500, "application/json", `{"code":"E_DB","message":"database unavailable"}`))
	if checkNames(r) != "status=passed, content type=passed, body=failed" {
		t.Fatalf("%+v", r)
	}
	m := r.Checks[2].Mismatches
	if len(m) != 1 || m[0].Field != "body.code" || m[0].Expected != "integer" || m[0].Actual != `string "E_DB"` {
		t.Fatalf("%+v", m)
	}
	r = project.CheckResponseContract(ep, exchange(200, "application/json", `{"id":0,"status":"lost"}`))
	got := map[string]string{}
	for _, x := range r.Checks[2].Mismatches {
		got[x.Field] = x.Expected + " / " + x.Actual
	}
	if got["body.name"] != "required / missing" || got["body.id"] != "≥ 1 / 0" || got["body.status"] != `one of "available", "sold" / "lost"` {
		t.Fatalf("%v", got)
	}
	r = project.CheckResponseContract(ep, exchange(200, "text/html", "<html></html>"))
	if checkNames(r) != "status=passed, content type=failed" || r.Checks[1].Mismatches[0].Expected != "application/json" || r.Checks[1].Mismatches[0].Actual != "text/html" {
		t.Fatalf("%+v", r)
	}
	r = project.CheckResponseContract(ep, exchange(200, "application/json", "{not json"))
	if r.Checks[2].Outcome != "failed" || r.Checks[2].Mismatches[0].Expected != "JSON" {
		t.Fatalf("%+v", r)
	}
	// Undocumented statuses stop at the status: there is nothing else to compare with.
	r = project.CheckResponseContract(ep, exchange(301, "", ""))
	if r.Documented || checkNames(r) != "status=failed" {
		t.Fatalf("301: %+v", r)
	}
	r = project.CheckResponseContract(ep, exchange(204, "application/json", `{"id":1}`))
	if checkNames(r) != "status=passed, no body=failed" {
		t.Fatalf("204 with a body: %+v", r)
	}
	// A body the contract describes is missed when it does not come.
	r = project.CheckResponseContract(ep, exchange(200, "", ""))
	if checkNames(r) != "status=passed, body=failed" || r.Checks[1].Mismatches[0].Actual != "empty body" {
		t.Fatalf("missing body: %+v", r)
	}
}

func TestContractChecksListWhatWasNotValidated(t *testing.T) {
	ep := petEndpoint()
	pet := ep.Operation["responses"].(map[string]any)["200"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)
	props := pet["properties"].(map[string]any)
	props["owner"] = map[string]any{"oneOf": []any{map[string]any{"type": "string"}, map[string]any{"type": "integer"}}}
	props["name"] = map[string]any{"type": "string", "pattern": "^(?!admin).+$"}
	props["tags"] = map[string]any{"type": "array", "items": map[string]any{"type": "string", "pattern": "^[a-z]+$"}}
	r := project.CheckResponseContract(ep, exchange(200, "application/json", `{"id":2,"name":"Mia","tags":["cat"]}`))
	if checkNames(r) != "status=passed, content type=passed, body=partial" {
		t.Fatalf("%+v", r)
	}
	gaps := map[string]string{}
	for _, g := range r.NotValidated {
		gaps[g.Rule] = g.Reason
	}
	if len(gaps) != 2 || gaps["body.owner oneOf"] != "unsupported" || gaps["body.name pattern"] != "lookahead unsupported" {
		t.Fatalf("%+v", r.NotValidated)
	}
	// Supported rules beside unsupported ones are still checked.
	r = project.CheckResponseContract(ep, exchange(200, "application/json", `{"id":2,"name":"Mia","tags":["Cat"]}`))
	if r.Checks[2].Outcome != "failed" || r.Checks[2].Mismatches[0].Field != "body.tags[0]" {
		t.Fatalf("%+v", r.Checks[2])
	}
	// A body that was not kept whole is not checked at all.
	cut := exchange(200, "application/json", `[{"id":1}`)
	cut.Truncated = true
	r = project.CheckResponseContract(petEndpoint(), cut)
	if checkNames(r) != "status=passed, content type=passed, body=skipped" || len(r.NotValidated) != 1 || r.NotValidated[0].Rule != "body" {
		t.Fatalf("%+v", r)
	}
}

func TestSendNeverFollowsRedirectsWhenAsked(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://elsewhere.test/pets/42", http.StatusMovedPermanently)
	}))
	defer server.Close()
	root := requestWorkspace(t, server.URL)
	result, err := project.Send(context.Background(), root, "staging", project.RequestDraft{Module: "api", Method: "GET", URL: "/pets/42"}, project.SendOptions{NoRedirects: true})
	if err != nil || result.Status != 301 || result.Headers.Get("Location") != "https://elsewhere.test/pets/42" {
		t.Fatalf("%+v %v", result, err)
	}
}

func failure(t *testing.T, root string, d project.RequestDraft) *project.TransportFailure {
	t.Helper()
	result, err := project.Send(context.Background(), root, "staging", d, project.SendOptions{})
	if err == nil || result.Failure == nil {
		t.Fatalf("%+v %v", result, err)
	}
	return result.Failure
}

func TestSendNamesTheNetworkFailure(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer slow.Close()
	f := failure(t, requestWorkspace(t, slow.URL), project.RequestDraft{Module: "api", Method: "GET", URL: "/", TimeoutMS: 50})
	if f.Kind != "timeout" || f.TimeoutMS != 50 {
		t.Fatalf("timeout: %+v", f)
	}

	listener, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := listener.Addr().String()
	listener.Close()
	f = failure(t, requestWorkspace(t, "http://"+closed), project.RequestDraft{Module: "api", Method: "GET", URL: "/"})
	if f.Kind != "refused" || f.Host != closed {
		t.Fatalf("refused: %+v", f)
	}

	f = failure(t, requestWorkspace(t, "http://reqscope-missing.invalid"), project.RequestDraft{Module: "api", Method: "GET", URL: "/"})
	if f.Kind != "dns" || f.Host != "reqscope-missing.invalid" {
		t.Fatalf("dns: %+v", f)
	}

	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer tls.Close()
	f = failure(t, requestWorkspace(t, tls.URL), project.RequestDraft{Module: "api", Method: "GET", URL: "/"})
	if f.Kind != "tls" || f.Detail != "self-signed" {
		t.Fatalf("tls: %+v", f)
	}
}
