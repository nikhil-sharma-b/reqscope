package project

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"
)

// SourceImportOptions contains local credential references, never credential values.
type SourceImportOptions struct {
	Interactive bool
	Environment string
	Module      string
	Headers     []RequestField
	Query       []RequestField
	Credentials *Credentials
	Context     context.Context
	// OnUnapprovedOrigin lets an interactive import approve an origin for
	// this attempt without writing a grant before the preview is accepted.
	OnUnapprovedOrigin func(origin string) error
	OnResourceVisited  func()
}
type SourceCandidate struct {
	Name         string         `json:"name"`
	Location     string         `json:"location"`
	Spec         map[string]any `json:"spec,omitempty"`
	Title        string         `json:"-"`
	Version      string         `json:"-"`
	discoveryURL string
}
type SourceDiscovery struct {
	Candidates      []SourceCandidate `json:"candidates"`
	Resources       []string          `json:"resources"`
	Hint            string            `json:"hint,omitempty"`
	Warnings        []string          `json:"warnings,omitempty"`
	NeedsJavaScript bool              `json:"-"`
	Checked         map[string]string `json:"-"`
}

// ValidateSourceURL checks a URL without loading a project or making a request.
func ValidateSourceURL(raw string) error {
	_, err := sourceURL(raw)
	return err
}

func sourceURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", Fail("invalid_input", "enter an absolute HTTP(S) URL")
	}
	if u.User != nil {
		return "", Fail("invalid_input", "remove user info")
	}
	if strings.Contains(raw, "#") {
		return "", Fail("invalid_input", "remove the #fragment")
	}
	origin, err := Origin(raw)
	if err != nil {
		return "", err
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return "", Fail("invalid_input", "invalid source query parameters")
	}
	for _, name := range slices.Sorted(maps.Keys(query)) {
		normalized := strings.ToLower(strings.ReplaceAll(name, "-", "_"))
		if normalized == "sig" || normalized == "signature" || sensitivePosition(normalized) {
			return "", Fail("invalid_input", "remove %s (authentication parameter)", normalized)
		}
		for _, value := range query[name] {
			if strings.Contains(value, "{{") {
				return "", Fail("invalid_input", "source URLs cannot embed credential references")
			}
		}
	}
	return origin, nil
}

// ApproveSourceOrigin is an interactive-only boundary. Grants are local to this project.
func ApproveSourceOrigin(root, raw string) error {
	return ApproveSourceOrigins(root, []string{raw})
}

// ApproveSourceOrigins remembers reviewed grants in one local access update.
func ApproveSourceOrigins(root string, urls []string) error {
	return changeSourceOriginApproval(root, urls, true)
}

// RevokeSourceOrigin removes a project's local import origin approval.
func RevokeSourceOrigin(root, raw string) error {
	return changeSourceOriginApproval(root, []string{raw}, false)
}

func changeSourceOriginApproval(root string, urls []string, approve bool) error {
	origins := make([]string, 0, len(urls))
	for _, raw := range urls {
		origin, err := sourceURL(raw)
		if err != nil {
			return err
		}
		origins = append(origins, origin)
	}
	if len(origins) == 0 {
		return nil
	}
	return locked(root, func() error {
		s, err := load(root)
		if err != nil {
			return err
		}
		a, p, err := readAccess(root, s)
		if err != nil {
			return err
		}
		changed := false
		for _, origin := range origins {
			if approve == a.SourceOrigins[origin] {
				continue
			}
			changed = true
			if approve {
				if a.SourceOrigins == nil {
					a.SourceOrigins = map[string]bool{}
				}
				a.SourceOrigins[origin] = true
			} else {
				delete(a.SourceOrigins, origin)
			}
		}
		if !changed {
			return nil
		}
		return writeAccess(p, a)
	})
}
func checkedSourceURL(root, raw string, opts SourceImportOptions) (string, error) {
	c := opts.Credentials
	if c == nil {
		c = DefaultCredentials
	}
	if err := c.Refresh(root); err != nil {
		return "", err
	}
	if c.Sanitize(raw) != raw {
		return "", Fail("invalid_input", "source URL contains protected credentials; use its raw URL with protected bindings")
	}
	return sourceURL(raw)
}
func checkSourceOrigin(root, raw string, opts SourceImportOptions) error {
	origin, err := checkedSourceURL(root, raw, opts)
	if err != nil {
		return err
	}
	if opts.OnUnapprovedOrigin == nil && opts.Environment != "" && opts.Module != "" {
		if _, err := CheckCLIAccess(root, opts.Environment, opts.Module, raw); err == nil {
			return nil
		}
	}
	approved := false
	if root != "" {
		err := locked(root, func() error {
			s, err := load(root)
			if err != nil {
				return err
			}
			a, _, err := readAccess(root, s)
			approved = a.SourceOrigins[origin]
			return err
		})
		if err != nil {
			return err
		}
	}
	if approved {
		return nil
	}
	if opts.OnUnapprovedOrigin != nil && opts.Interactive {
		return opts.OnUnapprovedOrigin(origin)
	}
	return Fail("access_denied", "source origin %s requires approval in the TUI", origin)
}

type sourceFetcher struct {
	root      string
	opts      SourceImportOptions
	bytes     int
	resources int
}

func (f *sourceFetcher) fetch(raw string) ([]byte, error) {
	ctx := f.opts.Context
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if f.resources >= 64 {
		return nil, importFailure(ImportLimit, "source resource limit of 64 exceeded")
	}
	if err := checkSourceOrigin(f.root, raw, f.opts); err != nil {
		return nil, err
	}
	f.resources++
	if f.opts.OnResourceVisited != nil {
		defer f.opts.OnResourceVisited()
	}
	c := f.opts.Credentials
	if c == nil {
		c = DefaultCredentials
	}
	if err := c.Refresh(f.root); err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DisableKeepAlives = true
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	if err := checkSourceOrigin(f.root, raw, f.opts); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if err != nil {
		return nil, Fail("invalid_input", "invalid source URL")
	}
	headers, query := f.opts.Headers, f.opts.Query
	if len(headers)+len(query) == 0 && f.opts.Environment != "" && f.opts.Module != "" {
		items, err := credentialItems(f.root, f.opts.Environment)
		if err != nil {
			return nil, err
		}
		for _, name := range keysCredentials(items) {
			item := items[name]
			if item.Module != f.opts.Module || item.Destination != raw {
				continue
			}
			field := RequestField{Name: item.Field, Value: "{{secret:" + item.Name + "}}"}
			if item.In == "header" {
				headers = append(headers, field)
			}
			if item.In == "query" {
				query = append(query, field)
			}
		}
	}
	if len(headers)+len(query) > 0 {
		d := RequestDraft{Module: f.opts.Module, Method: "GET", URL: raw, Headers: headers, Query: query}
		p, err := PrepareRequestWithCredentials(f.root, f.opts.Environment, d, f.opts.Interactive, c)
		if err != nil {
			return nil, err
		}
		if _, err = c.attach(f.root, f.opts.Environment, p); err != nil {
			return nil, err
		}
		req = p.request.WithContext(ctx)
	}
	response, err := client.Do(req)
	if err != nil {
		return nil, Fail("transport_error", "source fetch failed")
	}
	if response.StatusCode >= 300 && response.StatusCode < 400 {
		location, err := response.Location()
		response.Body.Close()
		if err != nil {
			return nil, Fail("transport_error", "invalid source redirect")
		}
		// A redirect changes the containing resource. Require the caller to use the final raw URL,
		// rather than resolving references against a misleading import location.
		if location.String() != raw {
			return nil, Fail("transport_error", "source redirected; supply the final raw URL %s", SanitizedDestination(location.String()))
		}
		return nil, Fail("transport_error", "source redirect cycle")
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		if response.StatusCode == http.StatusNotFound {
			return nil, failMissing(Missing{Kind: "source", Name: SanitizedDestination(raw)}, "transport_error", "source resource returned HTTP 404")
		}
		return nil, Fail("transport_error", "source resource returned HTTP %d", response.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(response.Body, int64(10*1024*1024-f.bytes+1)))
	response.Body.Close()
	if err != nil {
		return nil, Fail("transport_error", "source body read failed")
	}
	f.bytes += len(b)
	if f.bytes > 10*1024*1024 {
		return nil, importFailure(ImportSize, "source import exceeds 10 MiB")
	}
	// Prevent echoed credentials from reaching authoritative documents or refresh metadata.
	if c.Sanitize(string(b)) != string(b) {
		return nil, Fail("invalid_input", "source document contains protected credentials")
	}
	return b, nil
}

func DiscoverSource(root, raw string, opts SourceImportOptions) (SourceDiscovery, error) {
	return discoverSource(root, raw, opts, false)
}

// DiscoverImportSource verifies Swagger UI's declared documents before
// showing them as choices. Discovery and verification share the fetch limit.
func DiscoverImportSource(root, raw string, opts SourceImportOptions) (SourceDiscovery, error) {
	return discoverSource(root, raw, opts, true)
}

func discoverSource(root, raw string, opts SourceImportOptions, verify bool) (SourceDiscovery, error) {
	result := SourceDiscovery{Candidates: []SourceCandidate{}, Resources: []string{}}
	if verify {
		result.Checked = map[string]string{}
	}
	if _, err := checkedSourceURL(root, raw, opts); err != nil {
		return result, err
	}
	f := sourceFetcher{root: root, opts: opts}
	seen := map[string]bool{}
	documents := map[string]map[string]any{}
	fetch := func(location string) ([]byte, error) {
		result.Resources = append(result.Resources, location)
		data, err := f.fetch(location)
		if verify && err != nil {
			result.Checked[location] = err.Error()
		}
		return data, err
	}
	var visit func(string, int) error
	visit = func(location string, depth int) error {
		if seen[location] {
			return nil
		}
		seen[location] = true
		if depth > 8 {
			return importFailure(ImportLimit, "discovery depth limit exceeded")
		}
		if _, err := checkedSourceURL(root, location, opts); err != nil {
			return err
		}
		b, err := fetch(location)
		if err != nil {
			return err
		}
		if doc := sourceDocument(b); doc != nil {
			documents[location] = doc
			result.Candidates = append(result.Candidates, SourceCandidate{Name: location, Location: location})
			return nil
		}
		candidates, resources := staticSourceConfiguration(string(b))
		if verify {
			result.Checked[location] = "No static spec URL"
			if len(candidates)+len(resources) > 0 {
				result.Checked[location] = "Static Swagger UI configuration"
			} else if strings.Contains(string(b), "SwaggerUIBundle") || strings.Contains(string(b), "SwaggerUI(") {
				result.NeedsJavaScript = true
			}
		}
		base, _ := url.Parse(location)
		for _, candidate := range candidates {
			if candidate.Spec == nil {
				u, err := url.Parse(candidate.Location)
				if err != nil {
					continue
				}
				candidate.Location = base.ResolveReference(u).String()
				if _, err := checkedSourceURL(root, candidate.Location, opts); err != nil {
					continue
				}
			} else {
				candidate.Location = location
			}
			if candidate.Name == "" {
				candidate.Name = candidate.Location
			}
			duplicate := false
			for _, previous := range result.Candidates {
				if previous.Location == candidate.Location && previous.Name == candidate.Name {
					duplicate = true
				}
			}
			if !duplicate {
				result.Candidates = append(result.Candidates, candidate)
			}
		}
		var resourceError error
		for _, resource := range resources {
			u, err := url.Parse(resource)
			if err != nil {
				continue
			}
			if err := visit(base.ResolveReference(u).String(), depth+1); err != nil {
				if verify && isImportLimit(err) {
					return err
				}
				if resourceError == nil {
					resourceError = err
				}
				result.Warnings = append(result.Warnings, err.Error())
			}
		}
		if len(result.Candidates) == 0 {
			return resourceError
		}
		return nil
	}
	err := visit(raw, 0)
	if verify && (err == nil || !isImportLimit(err) && len(result.Resources) > 1) {
		candidates := result.Candidates
		result.Candidates = nil
		for _, candidate := range candidates {
			doc := candidate.Spec
			if doc == nil {
				doc = documents[candidate.Location]
				if !seen[candidate.Location] {
					seen[candidate.Location] = true
					b, fetchErr := fetch(candidate.Location)
					if isImportLimit(fetchErr) {
						return result, fetchErr
					}
					if fetchErr != nil {
						result.Warnings = append(result.Warnings, fetchErr.Error())
					} else {
						doc = sourceDocument(b)
						if doc == nil {
							result.Checked[candidate.Location] = "Not an OpenAPI or Swagger document"
						}
					}
					documents[candidate.Location] = doc
				}
			}
			if doc == nil {
				continue
			}
			info := object(doc["info"])
			candidate.Title, _ = info["title"].(string)
			candidate.Version, _ = doc["openapi"].(string)
			if format, err := postmanFormat(doc); format != "" || err != nil {
				// An unsupported version stays a candidate so importing it explains why.
				candidate.Title, _ = info["name"].(string)
				candidate.Version = "Postman Collection"
				if format != "" {
					candidate.Version = formatName(format, "")
				}
			} else if swagger, ok := doc["swagger"].(string); ok {
				candidate.Version = "Swagger " + swagger
			} else if candidate.Version != "" {
				candidate.Version = "OpenAPI " + candidate.Version
			}
			if candidate.Version != "" {
				result.Candidates = append(result.Candidates, candidate)
			}
		}
		err = nil
	}
	if len(result.Candidates) == 0 {
		result.Hint = "Static discovery found no specification. Supply the raw JSON/YAML URL with --url."
	}
	for i := range result.Candidates {
		if result.Candidates[i].Location != raw {
			result.Candidates[i].discoveryURL = raw
		}
	}
	return result, err
}

func sourceDocument(b []byte) map[string]any {
	var doc any
	if Decode(b, &doc) == nil {
		doc, _ = normalizeYAML(doc)
		m := object(doc)
		if m["openapi"] != nil || m["swagger"] != nil {
			return m
		}
		if format, err := postmanFormat(m); format != "" || err != nil {
			return m
		}
	}
	return nil
}

func isImportLimit(err error) bool {
	var failure *Error
	return errors.As(err, &failure) && (failure.ImportIssue == ImportLimit || failure.ImportIssue == ImportSize)
}

func ImportSource(root string, candidate SourceCandidate, preview bool, expectedDigest string, opts SourceImportOptions) (Specification, error) {
	return importSource(root, candidate, preview, expectedDigest, opts, false)
}

func importSource(root string, candidate SourceCandidate, preview bool, expectedDigest string, opts SourceImportOptions, allowDiscovery bool) (Specification, error) {
	if _, err := checkedSourceURL(root, candidate.Location, opts); err != nil {
		return Specification{}, err
	}
	f := sourceFetcher{root: root, opts: opts}
	r := resolver{documents: map[string][]byte{}, parsed: map[string]any{}, fetch: f.fetch, discoveryURL: candidate.discoveryURL}
	var rootBytes []byte
	if allowDiscovery {
		r.fetch = func(location string) ([]byte, error) {
			b, err := f.fetch(location)
			if location == candidate.Location && err == nil {
				rootBytes = b
			}
			return b, err
		}
	}
	var v any
	var err error
	if candidate.Spec != nil {
		r.embeddedName = candidate.Name
		// Re-read the containing resource so a changed embedded declaration cannot apply a stale preview.
		discovery, err := DiscoverSource(root, candidate.Location, opts)
		if err != nil {
			return Specification{}, err
		}
		var current *SourceCandidate
		for i := range discovery.Candidates {
			c := &discovery.Candidates[i]
			if c.Spec != nil && c.Name == candidate.Name && c.Location == candidate.Location {
				current = c
				break
			}
		}
		if current == nil {
			if allowDiscovery {
				return Specification{}, importFailure(ImportDiscovery, "the previously selected embedded specification is missing")
			}
			return Specification{}, Fail("revision_conflict", "embedded specification changed; discover again")
		}
		candidate = *current
		if err := checkSourceOrigin(root, candidate.Location, opts); err != nil {
			return Specification{}, err
		}
		b, marshalErr := json.Marshal(candidate.Spec)
		if marshalErr != nil {
			return Specification{}, Fail("invalid_input", "invalid embedded specification")
		}
		r.documents[candidate.Location] = b
		r.parsed[candidate.Location] = candidate.Spec
		v = candidate.Spec
	} else {
		v, err = r.read(candidate.Location)
	}
	if err != nil {
		return Specification{}, refreshImportError(err, rootBytes)
	}
	s, err := importResolvedSpecification(root, candidate.Location, "url", &r, v, preview, expectedDigest)
	err = refreshImportError(err, rootBytes)
	var failure *Error
	if errors.As(err, &failure) && (failure.Code == "invalid_input" || failure.Code == "unsupported_format") {
		if failure.ImportIssue != ImportDiscovery && (opts.OnUnapprovedOrigin == nil || failure.ImportIssue == "" && failure.Code != "unsupported_format") {
			return Specification{}, Fail(failure.Code, "remote contract is invalid or has missing/cyclic references; check the raw specification")
		}
	}
	return s, err
}

func refreshImportError(err error, rootBytes []byte) error {
	var failure *Error
	if errors.As(err, &failure) && failure.ImportIssue == "" && refreshNeedsDiscovery(rootBytes) {
		return importFailure(ImportDiscovery, "the source URL now points to Swagger UI")
	}
	return err
}

func refreshNeedsDiscovery(data []byte) bool {
	if len(data) == 0 || sourceDocument(data) != nil {
		return false
	}
	text := string(data)
	candidates, resources := staticSourceConfiguration(text)
	return len(candidates)+len(resources) > 0 || strings.Contains(text, "SwaggerUIBundle") || strings.Contains(text, "SwaggerUI(")
}

func keysCredentials(items map[string]localCredential) []string {
	names := make([]string, 0, len(items))
	for name := range items {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
