package project

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// A Postman collection imports by conversion. Its credential values are
// replaced before anything is stored, the sanitized collection is kept as
// the source document, and an OpenAPI 3.1 base is derived from it. The rest
// of the importer, refresh included, then treats it like any other contract.

const redactedValue = "[REDACTED]"

var (
	postmanSchema   = regexp.MustCompile(`^https?://schema\.(?:get)?postman\.com/json/collection/v(\d+)\.(\d+)\.\d+/`)
	postmanVariable = regexp.MustCompile(`\{\{([^{}]+)\}\}`)
	jsonStringPair  = regexp.MustCompile(`"((?:[^"\\]|\\.)*)"(\s*:\s*)"((?:[^"\\]|\\.)*)"`)
)

// postmanFormat names a supported Postman collection, returns "" for any
// other document and fails for Postman collections in other versions.
func postmanFormat(doc map[string]any) (string, error) {
	unsupported := Fail("unsupported_format", "this Postman collection version is not supported; export it as Collection v2.1")
	schema, _ := object(doc["info"])["schema"].(string)
	if m := postmanSchema.FindStringSubmatch(schema); m != nil {
		if m[1] == "2" && (m[2] == "0" || m[2] == "1") {
			return "postman-2." + m[2], nil
		}
		return "", unsupported
	}
	if strings.Contains(schema, "postman.com/json/collection") {
		return "", unsupported
	}
	if _, ok := doc["requests"].([]any); ok && doc["info"] == nil && doc["openapi"] == nil && doc["swagger"] == nil {
		return "", unsupported
	}
	return "", nil
}

func formatName(format, version string) string {
	switch {
	case strings.HasPrefix(format, "postman-"):
		return "Postman Collection v" + strings.TrimPrefix(format, "postman-")
	case version == "2.0":
		return "Swagger 2.0"
	default:
		return "OpenAPI " + version
	}
}

// FormatName is how the source format reads to people, such as
// "OpenAPI 3.1.0" or "Postman Collection v2.1".
func (s Specification) FormatName() string { return formatName(s.Format, s.Version) }

func isPostman(s Specification) bool { return strings.HasPrefix(s.Format, "postman-") }

// importPostman replaces the resolver's one document with the sanitized
// collection and returns the OpenAPI base derived from it.
func importPostman(r *resolver, doc map[string]any, format string) (map[string]any, []string, error) {
	if len(r.documents) != 1 {
		return nil, nil, Fail("invalid_input", "a Postman collection must be a single document")
	}
	sanitizePostman(doc)
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, nil, Fail("invalid_input", "invalid Postman collection")
	}
	for name := range r.documents {
		r.documents[name] = b
	}
	converted, diagnostics, err := convertPostman(doc)
	if err != nil {
		return nil, nil, err
	}
	if strings.Contains(string(b), redactedValue) {
		diagnostics = append(diagnostics, "Credential values in the collection were replaced with "+redactedValue+"; add them as credentials")
	}
	return converted, diagnostics, nil
}

func postmanSensitive(name string) bool {
	if sensitivePosition(name) {
		return true
	}
	lower := strings.ToLower(name)
	for _, part := range []string{"password", "passwd", "secret", "token", "apikey", "api_key", "api-key", "authorization", "cookie", "credential", "privatekey", "private_key"} {
		if strings.Contains(lower, part) {
			return true
		}
	}
	return false
}

// onlyVariables reports a value that names variables but holds no literal
// secret, such as "{{token}}" or "Bearer {{token}}".
func onlyVariables(value string) bool {
	rest := strings.TrimSpace(postmanVariable.ReplaceAllString(value, ""))
	switch strings.ToLower(rest) {
	case "", "bearer", "basic", "token", redactedValue:
		return true
	}
	return false
}

func redactString(value any) any {
	if s, ok := value.(string); ok && !onlyVariables(s) {
		return redactedValue
	}
	return value
}

// authKeep lists auth settings that configure a scheme without being secret.
var authKeep = map[string]bool{"key": true, "in": true, "username": true, "addTokenTo": true, "headerPrefix": true, "tokenType": true,
	"grant_type": true, "authUrl": true, "accessTokenUrl": true, "scope": true, "client_authentication": true, "tokenName": true, "algorithm": true}

func sanitizePostman(v any) {
	switch v := v.(type) {
	case []any:
		for _, x := range v {
			sanitizePostman(x)
		}
	case map[string]any:
		for k, x := range v {
			switch k {
			case "auth":
				sanitizeAuth(object(x))
			case "event":
				for _, event := range asList(x) {
					if script := object(object(event)["script"]); script != nil {
						script["exec"] = []any{}
						delete(script, "src")
					}
				}
			case "variable", "query", "urlencoded", "formdata":
				redactPairs(x, false)
			case "header":
				if text, ok := x.(string); ok {
					v[k] = redactHeaderText(text)
				} else {
					redactPairs(x, false)
				}
			case "cookie":
				for _, c := range asList(x) {
					if c := object(c); c != nil {
						if _, ok := c["value"]; ok {
							c["value"] = redactString(c["value"])
						}
					}
				}
			case "url":
				if text, ok := x.(string); ok {
					v[k] = redactRawURL(text)
				} else if u := object(x); u != nil {
					if raw, ok := u["raw"].(string); ok {
						u["raw"] = redactRawURL(raw)
					}
				}
			case "raw":
				if text, ok := x.(string); ok {
					v[k] = redactText(text)
				}
			case "body":
				if text, ok := x.(string); ok {
					v[k] = redactText(text)
				}
			case "graphql":
				if g := object(x); g != nil {
					if text, ok := g["variables"].(string); ok {
						g["variables"] = redactText(text)
					}
				}
			}
			sanitizePostman(v[k])
		}
	}
}

func sanitizeAuth(auth map[string]any) {
	for k, settings := range auth {
		if k == "type" {
			continue
		}
		if list, ok := settings.([]any); ok {
			for _, item := range list {
				if item := object(item); item != nil {
					if name, _ := item["key"].(string); !authKeep[name] {
						item["value"] = redactString(item["value"])
					}
				}
			}
		} else if fields := object(settings); fields != nil {
			for name, value := range fields {
				if !authKeep[name] {
					fields[name] = redactString(value)
				}
			}
		}
	}
}

func redactPairs(v any, force bool) {
	for _, item := range asList(v) {
		item := object(item)
		name, _ := item["key"].(string)
		if item != nil && (force || postmanSensitive(name) || item["type"] == "secret") {
			if _, ok := item["value"]; ok {
				item["value"] = redactString(item["value"])
			}
		}
	}
}

func redactHeaderText(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if name, value, ok := strings.Cut(line, ":"); ok && postmanSensitive(strings.TrimSpace(name)) && !onlyVariables(value) {
			lines[i] = name + ": " + redactedValue
		}
	}
	return strings.Join(lines, "\n")
}

func redactRawURL(raw string) string {
	base, query, ok := strings.Cut(raw, "?")
	if !ok {
		return raw
	}
	parts := strings.Split(query, "&")
	for i, part := range parts {
		if name, value, ok := strings.Cut(part, "="); ok && postmanSensitive(name) && !onlyVariables(value) {
			parts[i] = name + "=" + redactedValue
		}
	}
	return base + "?" + strings.Join(parts, "&")
}

// redactText replaces credential-named string values in a JSON-like body
// and name=value or name: value assignments in other text.
func redactText(text string) string {
	text = jsonStringPair.ReplaceAllStringFunc(text, func(pair string) string {
		m := jsonStringPair.FindStringSubmatch(pair)
		if !postmanSensitive(m[1]) || onlyVariables(m[3]) {
			return pair
		}
		return `"` + m[1] + `"` + m[2] + `"` + redactedValue + `"`
	})
	if trimmed := strings.TrimSpace(text); strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		return text
	}
	return authenticationAssignment.ReplaceAllStringFunc(text, func(assignment string) string {
		m := authenticationAssignment.FindStringSubmatch(assignment)
		if onlyVariables(m[2]) {
			return assignment
		}
		return m[1] + redactedValue
	})
}

func asList(v any) []any { a, _ := v.([]any); return a }

// postmanText reads a Postman description, which is a string or {content}.
func postmanText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	s, _ := object(v)["content"].(string)
	return s
}

type postmanPair struct {
	key, value, description, kind string
}

func postmanPairs(v any) []postmanPair {
	if text, ok := v.(string); ok {
		var pairs []postmanPair
		for _, line := range strings.Split(text, "\n") {
			if name, value, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(name) != "" {
				pairs = append(pairs, postmanPair{key: strings.TrimSpace(name), value: strings.TrimSpace(value)})
			}
		}
		return pairs
	}
	var pairs []postmanPair
	for _, item := range asList(v) {
		m := object(item)
		key, _ := m["key"].(string)
		if key == "" {
			continue
		}
		p := postmanPair{key: key, description: postmanText(m["description"])}
		p.kind, _ = m["type"].(string)
		if value, ok := m["value"]; ok && value != nil {
			p.value = fmt.Sprint(value)
		}
		pairs = append(pairs, p)
	}
	return pairs
}

type postmanAuth struct {
	security []any
	known    bool
}

type postmanConverter struct {
	collection  map[string]any
	paths       map[string]any
	owners      map[string]string
	origins     map[string]string
	order       []string
	tags        []any
	tagSeen     map[string]bool
	schemes     map[string]any
	apiKeys     map[string]string
	variables   map[string]bool
	scripts     int
	diagnostics []string
}

func convertPostman(collection map[string]any) (map[string]any, []string, error) {
	info := object(collection["info"])
	title, _ := info["name"].(string)
	if strings.TrimSpace(title) == "" {
		return nil, nil, Fail("invalid_input", "Postman collection info.name is required")
	}
	c := &postmanConverter{collection: collection, paths: map[string]any{}, owners: map[string]string{}, origins: map[string]string{},
		tagSeen: map[string]bool{}, schemes: map[string]any{}, apiKeys: map[string]string{}, variables: map[string]bool{}}
	c.countScripts(collection)
	doc := map[string]any{"openapi": "3.1.0", "paths": c.paths}
	outInfo := map[string]any{"title": title, "version": postmanVersion(info["version"])}
	if description := postmanText(info["description"]); description != "" {
		outInfo["description"] = description
	}
	doc["info"] = outInfo
	collectionAuth := postmanAuth{}
	if auth := object(collection["auth"]); auth != nil {
		collectionAuth = c.auth(auth, "The collection")
		if collectionAuth.known && len(collectionAuth.security) > 0 {
			doc["security"] = collectionAuth.security
		}
	}
	c.items(collection["item"], nil, postmanAuth{}, false)
	c.servers(doc)
	if len(c.tags) > 0 {
		doc["tags"] = c.tags
	}
	if len(c.schemes) > 0 {
		doc["components"] = map[string]any{"securitySchemes": c.schemes}
	}
	if c.scripts > 0 {
		c.diagnostics = append(c.diagnostics, fmt.Sprintf("Skipped %d Postman script%s; Reqscope does not run pre-request or test scripts", c.scripts, plural(c.scripts)))
	}
	if len(c.variables) > 0 {
		names := make([]string, 0, len(c.variables))
		for name := range c.variables {
			names = append(names, name)
		}
		sort.Strings(names)
		c.diagnostics = append(c.diagnostics, "Define these variables in an environment: "+strings.Join(names, ", "))
	}
	return doc, c.diagnostics, nil
}

func postmanVersion(v any) string {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	if m := object(v); m != nil {
		parts := []string{}
		for _, k := range []string{"major", "minor", "patch"} {
			if x, ok := m[k]; ok {
				parts = append(parts, fmt.Sprint(x))
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, ".")
		}
	}
	return "unversioned"
}

func (c *postmanConverter) countScripts(v any) {
	switch v := v.(type) {
	case []any:
		for _, x := range v {
			c.countScripts(x)
		}
	case map[string]any:
		c.scripts += len(asList(v["event"]))
		c.countScripts(v["item"])
	}
}

// auth turns a Postman auth block into a security requirement. known is
// false for auth types OpenAPI import does not cover.
func (c *postmanConverter) auth(auth map[string]any, owner string) postmanAuth {
	kind, _ := auth["type"].(string)
	setting := func(name string) string {
		settings := auth[kind]
		for _, item := range asList(settings) {
			if m := object(item); m["key"] == name {
				s, _ := m["value"].(string)
				return s
			}
		}
		s, _ := object(settings)[name].(string)
		return s
	}
	require := func(name string, scheme map[string]any) postmanAuth {
		c.schemes[name] = scheme
		return postmanAuth{security: []any{map[string]any{name: []any{}}}, known: true}
	}
	switch kind {
	case "noauth":
		return postmanAuth{security: []any{}, known: true}
	case "bearer":
		return require("bearerAuth", map[string]any{"type": "http", "scheme": "bearer"})
	case "basic":
		return require("basicAuth", map[string]any{"type": "http", "scheme": "basic"})
	case "apikey":
		in := setting("in")
		if in != "query" {
			in = "header"
		}
		name := setting("key")
		if name == "" {
			name = "X-API-Key"
		}
		signature := in + " " + name
		scheme, ok := c.apiKeys[signature]
		if !ok {
			scheme = "apiKeyAuth"
			if n := len(c.apiKeys); n > 0 {
				scheme += strconv.Itoa(n + 1)
			}
			c.apiKeys[signature] = scheme
		}
		return require(scheme, map[string]any{"type": "apiKey", "in": in, "name": name})
	}
	c.diagnostics = append(c.diagnostics, fmt.Sprintf("%s uses %s auth; Reqscope imports bearer, basic and API key auth, so set this up as a credential", owner, kind))
	return postmanAuth{}
}

func (c *postmanConverter) items(v any, tags []string, inherited postmanAuth, overridden bool) {
	for _, entry := range asList(v) {
		item := object(entry)
		if item == nil {
			continue
		}
		name, _ := item["name"].(string)
		auth, override := inherited, overridden
		if a := object(item["auth"]); a != nil && a["type"] != "inherit" {
			auth, override = c.auth(a, name), true
		}
		if children, ok := item["item"]; ok {
			path := append(append([]string{}, tags...), name)
			tag := strings.Join(path, " / ")
			if !c.tagSeen[tag] {
				c.tagSeen[tag] = true
				t := map[string]any{"name": tag}
				if description := postmanText(item["description"]); description != "" {
					t["description"] = description
				}
				c.tags = append(c.tags, t)
			}
			c.items(children, path, auth, override)
			continue
		}
		if _, ok := item["request"]; ok {
			c.request(item, name, tags, auth, override)
		}
	}
}

type postmanURL struct {
	origin string
	path   []string
	query  []postmanPair
	vars   []postmanPair
}

func parsePostmanURL(v any) (postmanURL, bool) {
	var u postmanURL
	raw, _ := v.(string)
	m := object(v)
	if m != nil {
		raw, _ = m["raw"].(string)
	}
	if m == nil && raw == "" {
		return u, false
	}
	// raw is what Postman sends; the structured fields refine it when present.
	rest, query, _ := strings.Cut(strings.SplitN(raw, "#", 2)[0], "?")
	scheme := ""
	if before, after, ok := strings.Cut(rest, "://"); ok && !strings.Contains(before, "/") {
		scheme, rest = before, after
	}
	host, path := rest, ""
	if strings.HasPrefix(rest, "/") {
		host, path = "", rest
	} else if i := strings.Index(rest, "/"); i >= 0 {
		host, path = rest[:i], rest[i:]
	}
	for _, segment := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		u.path = append(u.path, segment)
	}
	if path == "" {
		u.path = nil
	}
	for _, part := range strings.Split(query, "&") {
		if part == "" {
			continue
		}
		name, value, _ := strings.Cut(part, "=")
		u.query = append(u.query, postmanPair{key: name, value: value})
	}
	if m != nil {
		if protocol, ok := m["protocol"].(string); ok && protocol != "" {
			scheme = protocol
		}
		switch h := m["host"].(type) {
		case string:
			host = h
		case []any:
			parts := []string{}
			for _, x := range h {
				parts = append(parts, fmt.Sprint(x))
			}
			host = strings.Join(parts, ".")
		}
		if port, ok := m["port"].(string); ok && port != "" && !strings.Contains(host, ":") {
			host += ":" + port
		}
		switch p := m["path"].(type) {
		case string:
			u.path = strings.Split(strings.TrimPrefix(p, "/"), "/")
		case []any:
			u.path = nil
			for _, x := range p {
				if s, ok := x.(string); ok {
					u.path = append(u.path, s)
				} else if s, ok := object(x)["value"].(string); ok {
					u.path = append(u.path, s)
				}
			}
		}
		if _, ok := m["query"]; ok {
			u.query = postmanPairs(m["query"])
		}
		u.vars = postmanPairs(m["variable"])
	}
	if host != "" {
		u.origin = host
		if scheme != "" {
			u.origin = scheme + "://" + host
		}
	}
	return u, true
}

func (c *postmanConverter) useVariables(text string) {
	for _, m := range postmanVariable.FindAllStringSubmatch(text, -1) {
		if name := strings.TrimSpace(m[1]); !strings.HasPrefix(name, "$") {
			c.variables[name] = true
		}
	}
}

func (c *postmanConverter) request(item map[string]any, name string, tags []string, auth postmanAuth, override bool) {
	req := object(item["request"])
	if text, ok := item["request"].(string); ok {
		req = map[string]any{"url": text}
	}
	if req == nil {
		return
	}
	method, _ := req["method"].(string)
	if method == "" {
		method = "GET"
	}
	method = strings.ToLower(method)
	if !strings.Contains("|get|put|post|delete|options|head|patch|trace|", "|"+method+"|") {
		c.diagnostics = append(c.diagnostics, fmt.Sprintf("%s uses unsupported method %s; skipped", name, strings.ToUpper(method)))
		return
	}
	u, ok := parsePostmanURL(req["url"])
	if !ok {
		c.diagnostics = append(c.diagnostics, name+" has no URL; skipped")
		return
	}
	var params []any
	seen := map[string]bool{}
	add := func(in, key, value, description string, required bool) {
		identity := in + " " + key
		if in == "header" {
			identity = strings.ToLower(identity)
		}
		if seen[identity] {
			return
		}
		seen[identity] = true
		p := map[string]any{"name": key, "in": in, "schema": map[string]any{"type": "string"}}
		if required {
			p["required"] = true
		}
		if value != "" {
			p["example"] = value
		}
		if description != "" {
			p["description"] = description
		}
		params = append(params, p)
	}
	vars := map[string]postmanPair{}
	for _, v := range u.vars {
		vars[v.key] = v
	}
	segments := make([]string, len(u.path))
	for i, segment := range u.path {
		if strings.HasPrefix(segment, ":") && len(segment) > 1 {
			key := segment[1:]
			segments[i] = "{" + key + "}"
			add("path", key, vars[key].value, vars[key].description, true)
			continue
		}
		segments[i] = postmanVariable.ReplaceAllStringFunc(segment, func(ref string) string {
			key := strings.TrimSpace(ref[2 : len(ref)-2])
			add("path", key, ref, "", true)
			c.useVariables(ref)
			return "{" + key + "}"
		})
	}
	path := "/" + strings.Join(segments, "/")
	key := strings.ToUpper(method) + " " + path
	if owner, ok := c.owners[key]; ok {
		c.diagnostics = append(c.diagnostics, fmt.Sprintf("%s duplicates %s; kept %s", name, key, owner))
		return
	}
	c.owners[key] = name
	for _, q := range u.query {
		if !postmanSensitive(q.key) {
			add("query", q.key, q.value, q.description, false)
			c.useVariables(q.value)
		}
	}
	contentType := ""
	for _, h := range postmanPairs(req["header"]) {
		if strings.EqualFold(h.key, "content-type") {
			contentType = h.value
			continue
		}
		if !postmanSensitive(h.key) {
			add("header", h.key, h.value, h.description, false)
			c.useVariables(h.value)
		}
	}
	op := map[string]any{"summary": name, "responses": c.responses(item["response"])}
	if description := postmanText(req["description"]); description != "" {
		op["description"] = description
	}
	if len(tags) > 0 {
		op["tags"] = []any{strings.Join(tags, " / ")}
	}
	if len(params) > 0 {
		op["parameters"] = params
	}
	if body := c.body(object(req["body"]), contentType); body != nil {
		op["requestBody"] = body
	}
	if a := object(req["auth"]); a != nil && a["type"] != "inherit" {
		auth, override = c.auth(a, name), true
	}
	if override && auth.known {
		op["security"] = auth.security
	}
	pathItem := object(c.paths[path])
	if pathItem == nil {
		pathItem = map[string]any{}
		c.paths[path] = pathItem
	}
	pathItem[method] = op
	c.origins[key] = u.origin
	c.order = append(c.order, key)
	c.useVariables(u.origin)
}

func mediaForLanguage(language string) string {
	switch language {
	case "json":
		return "application/json"
	case "xml":
		return "application/xml"
	case "html":
		return "text/html"
	case "javascript":
		return "application/javascript"
	}
	return "text/plain"
}

func bodyExample(text, media string) any {
	// Decode as stored specifications are decoded, so numbers compare equal after a refresh.
	if strings.Contains(media, "json") && json.Valid([]byte(text)) {
		var v any
		if Decode([]byte(text), &v) == nil {
			if v, err := normalizeYAML(v); err == nil {
				return v
			}
		}
	}
	return text
}

func (c *postmanConverter) body(body map[string]any, contentType string) map[string]any {
	if body == nil || body["disabled"] == true {
		return nil
	}
	media := strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0])
	content := func(media string, entry map[string]any) map[string]any {
		return map[string]any{"content": map[string]any{media: entry}}
	}
	form := func(fields any, media string) map[string]any {
		properties := map[string]any{}
		for _, f := range postmanPairs(fields) {
			if f.kind == "file" {
				properties[f.key] = map[string]any{"type": "string", "format": "binary"}
				continue
			}
			property := map[string]any{"type": "string"}
			if f.value != "" {
				property["example"] = f.value
				c.useVariables(f.value)
			}
			if f.description != "" {
				property["description"] = f.description
			}
			properties[f.key] = property
		}
		if len(properties) == 0 {
			return nil
		}
		return content(media, map[string]any{"schema": map[string]any{"type": "object", "properties": properties}})
	}
	switch body["mode"] {
	case "raw":
		raw, _ := body["raw"].(string)
		if strings.TrimSpace(raw) == "" {
			return nil
		}
		if media == "" {
			language, _ := object(object(body["options"])["raw"])["language"].(string)
			media = mediaForLanguage(language)
		}
		c.useVariables(raw)
		return content(media, map[string]any{"example": bodyExample(raw, media)})
	case "urlencoded":
		return form(body["urlencoded"], "application/x-www-form-urlencoded")
	case "formdata":
		return form(body["formdata"], "multipart/form-data")
	case "graphql":
		g := object(body["graphql"])
		query, _ := g["query"].(string)
		example := map[string]any{"query": query}
		if variables, _ := g["variables"].(string); strings.TrimSpace(variables) != "" {
			example["variables"] = bodyExample(variables, "json")
		}
		c.useVariables(query)
		return content("application/json", map[string]any{"example": example})
	case "file":
		if media == "" {
			media = "application/octet-stream"
		}
		return content(media, map[string]any{"schema": map[string]any{"type": "string", "format": "binary"}})
	}
	return nil
}

func statusCode(v any) string {
	switch v := v.(type) {
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case string:
		if v != "" {
			return v
		}
	}
	return "default"
}

func (c *postmanConverter) responses(v any) map[string]any {
	type saved struct {
		name, media string
		example     any
	}
	byCode := map[string][]saved{}
	descriptions := map[string]string{}
	var codes []string
	for _, entry := range asList(v) {
		r := object(entry)
		if r == nil {
			continue
		}
		code := statusCode(r["code"])
		name, _ := r["name"].(string)
		if name == "" {
			name, _ = r["status"].(string)
		}
		if name == "" {
			name = "Response " + code
		}
		if _, ok := byCode[code]; !ok {
			codes = append(codes, code)
			descriptions[code] = name
		}
		s := saved{name: name}
		if body, _ := r["body"].(string); body != "" {
			for _, h := range postmanPairs(r["header"]) {
				if strings.EqualFold(h.key, "content-type") {
					s.media = strings.TrimSpace(strings.SplitN(h.value, ";", 2)[0])
				}
			}
			if s.media == "" {
				language, _ := r["_postman_previewlanguage"].(string)
				s.media = mediaForLanguage(language)
				if language == "" && json.Valid([]byte(body)) {
					s.media = "application/json"
				}
			}
			s.example = bodyExample(body, s.media)
		}
		byCode[code] = append(byCode[code], s)
	}
	responses := map[string]any{}
	if len(codes) == 0 {
		responses["default"] = map[string]any{"description": "No saved response in the Postman collection"}
		return responses
	}
	for _, code := range codes {
		response := map[string]any{"description": descriptions[code]}
		content := map[string]any{}
		group := byCode[code]
		for _, s := range group {
			if s.media == "" {
				continue
			}
			entry := object(content[s.media])
			if entry == nil {
				entry = map[string]any{}
				content[s.media] = entry
			}
			if len(group) == 1 {
				entry["example"] = s.example
				continue
			}
			examples := object(entry["examples"])
			if examples == nil {
				examples = map[string]any{}
				entry["examples"] = examples
			}
			name := s.name
			for i := 2; examples[name] != nil; i++ {
				name = fmt.Sprintf("%s %d", s.name, i)
			}
			examples[name] = map[string]any{"value": s.example}
		}
		if len(content) > 0 {
			response["content"] = content
		}
		responses[code] = response
	}
	return responses
}

// servers puts a shared origin on the document and differing origins on
// their operations. Postman variables become OpenAPI server variables.
func (c *postmanConverter) servers(doc map[string]any) {
	defaults := map[string]string{}
	for _, v := range postmanPairs(c.collection["variable"]) {
		defaults[v.key] = v.value
	}
	server := func(origin string) map[string]any {
		s := map[string]any{"url": postmanVariable.ReplaceAllString(origin, "{$1}")}
		variables := map[string]any{}
		for _, m := range postmanVariable.FindAllStringSubmatch(origin, -1) {
			variables[m[1]] = map[string]any{"default": defaults[m[1]]}
		}
		if len(variables) > 0 {
			s["variables"] = variables
		}
		return s
	}
	unique := []string{}
	seen := map[string]bool{}
	for _, key := range c.order {
		if origin := c.origins[key]; origin != "" && !seen[origin] {
			seen[origin] = true
			unique = append(unique, origin)
		}
	}
	if len(unique) == 0 {
		return
	}
	shared := len(unique) == 1
	for _, key := range c.order {
		if c.origins[key] == "" {
			shared = false
		}
	}
	if shared {
		doc["servers"] = []any{server(unique[0])}
	} else {
		for _, key := range c.order {
			if origin := c.origins[key]; origin != "" {
				method, path, _ := strings.Cut(key, " ")
				object(object(c.paths[path])[strings.ToLower(method)])["servers"] = []any{server(origin)}
			}
		}
	}
	c.diagnostics = append(c.diagnostics, fmt.Sprintf("Requests went to %s; set it as each environment's base URL", strings.Join(unique, ", ")))
	for _, origin := range unique {
		for _, m := range postmanVariable.FindAllStringSubmatch(origin, -1) {
			delete(c.variables, strings.TrimSpace(m[1]))
		}
	}
}
