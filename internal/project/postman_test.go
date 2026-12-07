package project_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

// shopCollection plants a value containing "s3cret" in every place Postman
// keeps credentials; none of them may reach the project.
const shopCollection = `{
  "info": {"_postman_id": "1f0c", "name": "Shop API", "description": "Orders and users",
    "schema": "https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},
  "auth": {"type": "bearer", "bearer": [{"key": "token", "value": "live-bearer-s3cret", "type": "string"}]},
  "variable": [{"key": "baseUrl", "value": "https://shop.example.com/api"}, {"key": "apiToken", "value": "var-s3cret"},
    {"key": "region", "value": "eu-vault-s3cret", "type": "secret"}],
  "event": [{"listen": "prerequest", "script": {"type": "text/javascript", "exec": ["pm.environment.set('token', 'script-s3cret')"]}}],
  "item": [
    {"name": "Users", "description": "User accounts", "item": [
      {"name": "Get user", "request": {"method": "GET",
        "header": [{"key": "Accept", "value": "application/json"}, {"key": "Authorization", "value": "Bearer header-s3cret"}],
        "url": {"raw": "{{baseUrl}}/users/:id?expand=orders&access_token=query-s3cret", "host": ["{{baseUrl}}"], "path": ["users", ":id"],
          "query": [{"key": "expand", "value": "orders", "description": "Related records"}, {"key": "access_token", "value": "query-s3cret"},
            {"key": "debug", "value": "1", "disabled": true}],
          "variable": [{"key": "id", "value": "42", "description": "User ID"}]}},
        "response": [
          {"name": "Found", "status": "OK", "code": 200,
            "originalRequest": {"method": "GET", "header": [{"key": "Authorization", "value": "Bearer original-s3cret"}], "url": "{{baseUrl}}/users/42?token=raw-s3cret"},
            "header": [{"key": "Content-Type", "value": "application/json"}, {"key": "Set-Cookie", "value": "session=cookie-s3cret"}],
            "cookie": [{"name": "session", "value": "jar-s3cret"}],
            "body": "{\"id\": 42, \"name\": \"Ada\", \"accessToken\": \"body-s3cret\"}"},
          {"name": "Missing", "status": "Not Found", "code": 404, "body": ""}]},
      {"name": "Log in", "auth": {"type": "noauth"}, "request": {"method": "POST",
        "header": [{"key": "Content-Type", "value": "application/json"}],
        "body": {"mode": "raw", "raw": "{\n  \"email\": \"ada@example.com\",\n  \"password\": \"body-pw-s3cret\"\n}", "options": {"raw": {"language": "json"}}},
        "url": "{{baseUrl}}/sessions"}},
      {"name": "Admin", "auth": {"type": "basic", "basic": [{"key": "username", "value": "admin"}, {"key": "password", "value": "basic-s3cret"}]}, "item": [
        {"name": "Upload avatar", "request": {"method": "PUT",
          "body": {"mode": "formdata", "formdata": [{"key": "avatar", "type": "file", "src": "/tmp/a.png"}, {"key": "caption", "value": "Me", "type": "text"}]},
          "url": {"raw": "{{baseUrl}}/users/:id/avatar", "host": ["{{baseUrl}}"], "path": ["users", ":id", "avatar"]}}}]}]},
    {"name": "Create order", "event": [{"listen": "test", "script": {"exec": ["pm.test('ok', () => {})"]}}],
      "request": {"method": "POST",
        "auth": {"type": "apikey", "apikey": [{"key": "key", "value": "X-Shop-Key"}, {"key": "value", "value": "apikey-s3cret"}, {"key": "in", "value": "header"}]},
        "body": {"mode": "urlencoded", "urlencoded": [{"key": "sku", "value": "A-1"}, {"key": "client_secret", "value": "form-s3cret"}]},
        "url": "{{baseUrl}}/stores/{{storeId}}/orders"}},
    {"name": "Create order again", "request": {"method": "POST", "url": "{{baseUrl}}/stores/{{storeId}}/orders"}},
    {"name": "Search", "request": {"method": "POST", "auth": {"type": "oauth2", "oauth2": [{"key": "accessToken", "value": "oauth-s3cret"}]},
      "body": {"mode": "graphql", "graphql": {"query": "{ orders { id } }", "variables": "{\"first\": 2}"}}, "url": "{{baseUrl}}/graphql"}},
    {"name": "Copy order", "request": {"method": "COPY", "url": "{{baseUrl}}/orders/1"}}
  ]
}`

func writeCollection(t *testing.T, content string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "shop.postman_collection.json")
	if err := os.WriteFile(file, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}

func postmanEndpoint(t *testing.T, s project.Specification, method, path string) project.Endpoint {
	t.Helper()
	for _, ep := range s.Endpoints {
		if ep.Method == method && ep.Path == path {
			return ep
		}
	}
	var have []string
	for _, ep := range s.Endpoints {
		have = append(have, ep.Method+" "+ep.Path)
	}
	t.Fatalf("missing %s %s; have %v", method, path, have)
	return project.Endpoint{}
}

func parameter(t *testing.T, ep project.Endpoint, in, name string) map[string]any {
	t.Helper()
	params, _ := ep.Operation["parameters"].([]any)
	for _, p := range params {
		m := p.(map[string]any)
		if m["in"] == in && m["name"] == name {
			return m
		}
	}
	return nil
}

func jsonOf(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestPostmanCollectionBecomesOperations(t *testing.T) {
	root := remoteRoot(t)
	s, err := project.ImportSpecification(root, writeCollection(t, shopCollection), true)
	if err != nil {
		t.Fatal(err)
	}
	if s.Format != "postman-2.1" || s.FormatName() != "Postman Collection v2.1" || s.Base["info"].(map[string]any)["title"] != "Shop API" {
		t.Fatalf("format %q %q, info %v", s.Format, s.FormatName(), s.Base["info"])
	}
	if len(s.Endpoints) != 5 {
		t.Fatalf("want 5 operations, got %d", len(s.Endpoints))
	}
	if got := jsonOf(s.Base["servers"]); got != `[{"url":"{baseUrl}","variables":{"baseUrl":{"default":"https://shop.example.com/api"}}}]` {
		t.Fatalf("servers %s", got)
	}
	if got := jsonOf(s.Base["security"]); got != `[{"bearerAuth":[]}]` {
		t.Fatalf("collection security %s", got)
	}

	user := postmanEndpoint(t, s, "GET", "/users/{id}")
	if user.Operation["summary"] != "Get user" || jsonOf(user.Operation["tags"]) != `["Users"]` {
		t.Fatalf("summary/tags: %v", user.Operation)
	}
	if id := parameter(t, user, "path", "id"); id == nil || id["required"] != true || id["example"] != "42" || id["description"] != "User ID" {
		t.Fatalf("path parameter: %v", id)
	}
	if q := parameter(t, user, "query", "expand"); q == nil || q["example"] != "orders" || q["description"] != "Related records" {
		t.Fatalf("query parameter: %v", q)
	}
	if parameter(t, user, "query", "debug") == nil || parameter(t, user, "header", "Accept") == nil {
		t.Fatal("disabled query entry or plain header dropped")
	}
	if parameter(t, user, "query", "access_token") != nil || parameter(t, user, "header", "Authorization") != nil {
		t.Fatal("credential fields belong to credentials, not the contract")
	}
	responses := user.Operation["responses"].(map[string]any)
	found := responses["200"].(map[string]any)
	if found["description"] != "Found" || jsonOf(found["content"]) != `{"application/json":{"example":{"accessToken":"[REDACTED]","id":42,"name":"Ada"}}}` {
		t.Fatalf("200 response: %s", jsonOf(found))
	}
	if responses["404"].(map[string]any)["description"] != "Missing" {
		t.Fatalf("404 response: %v", responses["404"])
	}
	if _, inherited := user.Operation["security"]; inherited {
		t.Fatal("collection auth should not be repeated on the operation")
	}

	login := postmanEndpoint(t, s, "POST", "/sessions")
	if jsonOf(login.Operation["security"]) != "[]" {
		t.Fatalf("noauth security: %v", login.Operation["security"])
	}
	body := login.Operation["requestBody"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)
	if jsonOf(body["example"]) != `{"email":"ada@example.com","password":"[REDACTED]"}` {
		t.Fatalf("raw JSON body: %v", body)
	}
	if jsonOf(login.Operation["responses"]) != `{"default":{"description":"No saved response in the Postman collection"}}` {
		t.Fatalf("default response: %v", login.Operation["responses"])
	}

	avatar := postmanEndpoint(t, s, "PUT", "/users/{id}/avatar")
	if jsonOf(avatar.Operation["tags"]) != `["Users / Admin"]` || jsonOf(avatar.Operation["security"]) != `[{"basicAuth":[]}]` {
		t.Fatalf("folder tag/auth: %v %v", avatar.Operation["tags"], avatar.Operation["security"])
	}
	form := jsonOf(avatar.Operation["requestBody"])
	if form != `{"content":{"multipart/form-data":{"schema":{"properties":{"avatar":{"format":"binary","type":"string"},"caption":{"example":"Me","type":"string"}},"type":"object"}}}}` {
		t.Fatalf("form-data body: %s", form)
	}

	order := postmanEndpoint(t, s, "POST", "/stores/{storeId}/orders")
	if p := parameter(t, order, "path", "storeId"); p == nil || p["example"] != "{{storeId}}" {
		t.Fatalf("variable path segment: %v", p)
	}
	if order.Operation["summary"] != "Create order" || jsonOf(order.Operation["security"]) != `[{"apiKeyAuth":[]}]` {
		t.Fatalf("first duplicate kept, api key auth: %v", order.Operation)
	}
	encoded := jsonOf(order.Operation["requestBody"])
	if encoded != `{"content":{"application/x-www-form-urlencoded":{"schema":{"properties":{"client_secret":{"example":"[REDACTED]","type":"string"},"sku":{"example":"A-1","type":"string"}},"type":"object"}}}}` {
		t.Fatalf("urlencoded body: %s", encoded)
	}
	schemes := jsonOf(s.Base["components"].(map[string]any)["securitySchemes"])
	if schemes != `{"apiKeyAuth":{"in":"header","name":"X-Shop-Key","type":"apiKey"},"basicAuth":{"scheme":"basic","type":"http"},"bearerAuth":{"scheme":"bearer","type":"http"}}` {
		t.Fatalf("security schemes: %s", schemes)
	}

	search := postmanEndpoint(t, s, "POST", "/graphql")
	if got := jsonOf(search.Operation["requestBody"]); got != `{"content":{"application/json":{"example":{"query":"{ orders { id } }","variables":{"first":2}}}}}` {
		t.Fatalf("graphql body: %s", got)
	}

	diagnostics := strings.Join(s.Diagnostics, "\n")
	for _, want := range []string{
		"Skipped 2 Postman scripts",
		"Create order again duplicates POST /stores/{storeId}/orders",
		"Copy order uses unsupported method COPY",
		"Search uses oauth2 auth",
		"Requests went to {{baseUrl}}; set it as each environment's base URL",
		"Define these variables in an environment: storeId",
		"[REDACTED]",
	} {
		if !strings.Contains(diagnostics, want) {
			t.Errorf("diagnostics lack %q:\n%s", want, diagnostics)
		}
	}
}

func TestPostmanImportStoresNoCredentials(t *testing.T) {
	root := remoteRoot(t)
	file := writeCollection(t, shopCollection)
	preview, err := project.ImportSpecification(root, file, true)
	if err != nil {
		t.Fatal(err)
	}
	s, err := project.ImportReviewedSpecification(root, file, preview.Digest)
	if err != nil {
		t.Fatal("reviewed digest is not stable:", err)
	}
	stored, err := os.ReadFile(filepath.Join(root, "specs", s.ID+".yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(stored), "s3cret") {
		for _, line := range strings.Split(string(stored), "\n") {
			if strings.Contains(line, "s3cret") {
				t.Error(strings.TrimSpace(line))
			}
		}
		t.Fatal("credential values were stored")
	}
	if !strings.Contains(string(stored), "Get user") {
		t.Fatal("collection document was not retained")
	}
	if strings.Contains(string(stored), "pm.environment") || strings.Contains(string(stored), "pm.test") {
		t.Fatal("script code was stored")
	}
}

func TestPostmanRefreshKeepsEndpointIDs(t *testing.T) {
	root := remoteRoot(t)
	file := writeCollection(t, shopCollection)
	s, err := project.ImportSpecification(root, file, false)
	if err != nil {
		t.Fatal(err)
	}
	unchanged := previewRefresh(t, root, s.ID)
	if len(unchanged.Added)+len(unchanged.Changed)+len(unchanged.Removed) != 0 {
		t.Fatalf("refreshing the same collection changed it: %+v", unchanged)
	}
	added := strings.Replace(shopCollection, `{"name": "Copy order"`,
		`{"name": "List orders", "request": {"method": "GET", "url": "{{baseUrl}}/orders"}}, {"name": "Copy order"`, 1)
	if err := os.WriteFile(file, []byte(added), 0600); err != nil {
		t.Fatal(err)
	}
	p := previewRefresh(t, root, s.ID)
	if len(p.Added) != 1 || p.Added[0].Path != "/orders" || len(p.Changed)+len(p.Removed) != 0 {
		t.Fatalf("refresh impact: %+v", p)
	}
	applyRefresh(t, root, s.ID, p.Token)
	after, err := project.Specifications(root)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, ep := range after[0].Endpoints {
		ids[ep.ID] = true
	}
	for _, ep := range s.Endpoints {
		if !ids[ep.ID] {
			t.Fatalf("lost endpoint ID for %s %s", ep.Method, ep.Path)
		}
	}
	if after[0].Format != "postman-2.1" {
		t.Fatalf("refresh lost the format: %q", after[0].Format)
	}
}

func TestPostmanSourcesRefuseContractEdits(t *testing.T) {
	root := remoteRoot(t)
	s, err := project.ImportSpecification(root, writeCollection(t, shopCollection), false)
	if err != nil {
		t.Fatal(err)
	}
	edit := project.ContractEdit{SourceID: s.ID, Revision: s.Revision, ImportedEdit: true, Path: "/orders", Method: "GET",
		Value: map[string]any{"responses": map[string]any{"200": map[string]any{"description": "OK"}}}}
	if _, err := project.EditContract(root, "endpoint", "create", edit, true); err == nil || !strings.Contains(err.Error(), "edit the collection in Postman") {
		t.Fatalf("contract edit on a Postman source: %v", err)
	}
}

func TestPostmanVersionsAndRejections(t *testing.T) {
	root := remoteRoot(t)
	v20 := `{"info": {"name": "Old", "schema": "https://schema.getpostman.com/json/collection/v2.0.0/collection.json"},
		"auth": {"type": "bearer", "bearer": {"token": "v20-s3cret"}},
		"item": [{"name": "Ping", "request": "https://api.example.com/v1/ping"}]}`
	s, err := project.ImportSpecification(root, writeCollection(t, v20), true)
	if err != nil {
		t.Fatal(err)
	}
	ping := postmanEndpoint(t, s, "GET", "/v1/ping")
	if s.Format != "postman-2.0" || jsonOf(s.Base["servers"]) != `[{"url":"https://api.example.com"}]` || ping.Operation["summary"] != "Ping" {
		t.Fatalf("v2.0: %q %v %v", s.Format, s.Base["servers"], ping.Operation)
	}
	for _, raw := range s.Documents {
		if strings.Contains(string(raw), "s3cret") {
			t.Fatal("v2.0 auth object kept its token")
		}
	}
	for name, doc := range map[string]string{
		"v1":      `{"id": "1", "name": "Legacy", "order": [], "requests": [{"id": "a", "url": "https://x.test", "method": "GET"}]}`,
		"unknown": `{"info": {"name": "Next", "schema": "https://schema.getpostman.com/json/collection/v3.0.0/collection.json"}, "item": []}`,
	} {
		_, err := project.ImportSpecification(root, writeCollection(t, doc), true)
		var failure *project.Error
		if err == nil || !errors.As(err, &failure) || failure.Code != "unsupported_format" || !strings.Contains(err.Error(), "export it as Collection v2.1") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPostmanCollectionFromRawURL(t *testing.T) {
	root := remoteRoot(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, shopCollection)
	}))
	defer server.Close()
	location := server.URL + "/shop.json"
	if err := project.ApproveSourceOrigin(root, location); err != nil {
		t.Fatal(err)
	}
	discovery, err := project.DiscoverImportSource(root, location, project.SourceImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(discovery.Candidates) != 1 || discovery.Candidates[0].Title != "Shop API" || discovery.Candidates[0].Version != "Postman Collection v2.1" {
		t.Fatalf("%+v", discovery)
	}
	s, err := project.ImportSource(root, discovery.Candidates[0], false, "", project.SourceImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if s.Mode != "url" || s.Format != "postman-2.1" || len(s.Endpoints) != 5 {
		t.Fatalf("%s %s %d", s.Mode, s.Format, len(s.Endpoints))
	}
	for _, raw := range s.Documents {
		if strings.Contains(string(raw), "s3cret") {
			t.Fatal("remote collection stored credentials")
		}
	}
}
