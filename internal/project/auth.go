package project

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// The auth a request sends: nothing, the environment's sign-in, or one of
// its credentials written secret:<name>. An empty choice inherits it from
// the level above: a saved request from its endpoint, an endpoint from its
// environment.
const (
	AuthNone   = "none"
	AuthSignIn = "sign-in"
	// AuthInherit is an endpoint's choice to send the environment's auth
	// even though its contract marks it public.
	AuthInherit = "inherit"
	authSecret  = "secret:"
)

// Where a request's auth comes from, most specific first.
const (
	AuthFromRequest     = "request"
	AuthFromEndpoint    = "endpoint"
	AuthFromContract    = "contract"
	AuthFromEnvironment = "environment"
)

// AuthSecret is the choice that sends the credential called name.
func AuthSecret(name string) string { return authSecret + name }

// RequestAuth is the auth a request sends and where that choice comes from:
// environment, endpoint, request or contract. Endpoint is what its endpoint
// sends, which a saved request inherits; Environment is what its environment
// sends, which an endpoint inherits unless the contract marks it Public.
type RequestAuth struct {
	Use         string `json:"use"`
	From        string `json:"from"`
	Endpoint    string `json:"endpoint"`
	Environment string `json:"environment"`
	Public      bool   `json:"public,omitempty"`
	// Missing: Use names a credential the environment doesn't have.
	Missing bool `json:"missing,omitempty"`
}

// Credential is the name of the credential the auth sends, if it sends one.
func (a RequestAuth) Credential() string {
	name, ok := strings.CutPrefix(a.Use, authSecret)
	if !ok {
		return ""
	}
	return name
}

// sameBase says whether two base URLs are the same once a trailing slash is
// ignored.
func sameBase(a, b string) bool {
	a, b = APIAddress(a), APIAddress(b)
	return a != "" && strings.TrimRight(a, "/") == strings.TrimRight(b, "/")
}

// APIAddress is a base URL as a credential is bound to it: absolute, with no
// query or fragment. It is empty for a base URL that is not absolute.
func APIAddress(base string) string {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || !u.IsAbs() {
		return ""
	}
	u.RawQuery, u.ForceQuery, u.Fragment = "", false, ""
	return u.String()
}

// CoversBase says whether a credential bound to destination is sent with
// every request beneath base.
func CoversBase(destination, base string) bool { return sameBase(destination, base) }

// coversAPI says whether a credential was saved for its API's base URL, so
// every request beneath that URL may carry it.
func coversAPI(item localCredential, base string) bool {
	return len(item.Destinations) == 0 && item.In != "body" && sameBase(item.Destination, base)
}

// environmentAuth is what an environment sends with every request to module.
// Without a choice it is the sign-in when there is one, otherwise the only
// credential covering the API.
func environmentAuth(e Environment, module, base string, items map[string]localCredential) string {
	if use := e.Auth[module]; use != "" {
		return use
	}
	if e.SignIn != nil && e.SignIn.Module == module {
		return AuthSignIn
	}
	only := ""
	for name, item := range items {
		if item.Module != module || !coversAPI(item, base) {
			continue
		}
		if only != "" {
			return AuthNone
		}
		only = name
	}
	if only != "" {
		return AuthSecret(only)
	}
	return AuthNone
}

// endpointAuthKey names an endpoint in the project's endpoint auth.
func endpointAuthKey(module, method, path string) string {
	return module + " " + strings.ToUpper(method) + " " + path
}

// resolveAuth is the auth request d to module sends: its own choice, else
// its endpoint's, else its environment's.
func resolveAuth(m Manifest, e Environment, endpoint *Endpoint, d RequestDraft, module, base string, items map[string]localCredential) RequestAuth {
	a := RequestAuth{Environment: environmentAuth(e, module, base, items)}
	a.Use, a.From = a.Environment, AuthFromEnvironment
	if endpoint != nil {
		use := m.EndpointAuth[endpointAuthKey(endpoint.ModuleID, endpoint.Method, endpoint.Path)]
		a.Public = public(*endpoint)
		switch {
		case use == AuthInherit:
		case use != "":
			a.Use, a.From = use, AuthFromEndpoint
		case a.Public:
			a.Use, a.From = AuthNone, AuthFromContract
		}
	}
	a.Endpoint = a.Use
	if d.Auth != "" {
		a.Use, a.From = d.Auth, AuthFromRequest
	}
	if name := a.Credential(); name != "" {
		_, ok := items[name]
		a.Missing = !ok
	}
	if a.Use == AuthSignIn {
		a.Missing = e.SignIn == nil || e.SignIn.Module != module
	}
	return a
}

// AuthFor is the auth draft d sends in env and where that choice comes from.
func AuthFor(root, env string, d RequestDraft) (RequestAuth, error) {
	if err := validateAuthChoice(d.Auth); err != nil {
		return RequestAuth{}, err
	}
	s, err := Load(root)
	if err != nil {
		return RequestAuth{}, err
	}
	e, err := s.Resolve(env)
	if err != nil {
		return RequestAuth{}, err
	}
	var endpoint *Endpoint
	if d.EndpointID != "" {
		if endpoint, err = lookupEndpoint(root, d.EndpointID); err != nil {
			return RequestAuth{}, err
		}
		if endpoint != nil {
			d.Module = endpoint.ModuleID
		}
	}
	review, err := resolvedReview(e.Environment, nil)
	if err != nil {
		return RequestAuth{}, err
	}
	items, err := credentialItems(root, env)
	if err != nil {
		return RequestAuth{}, err
	}
	return resolveAuth(s.Manifest, e.Environment, endpoint, d, d.Module, review.BaseURLs[d.Module], items), nil
}

// addAuthReference puts the credential the auth chose where it is sent, as
// an opaque reference, for a target under the API's base URL. A request
// that sets that header or query parameter itself keeps its own.
func addAuthReference(auth RequestAuth, items map[string]localCredential, base, target string, headers http.Header, query url.Values) error {
	if !underBase(base, target) {
		return nil
	}
	if auth.Use == AuthSignIn && auth.Missing {
		return failMissing(Missing{Kind: "sign-in", Name: AuthSignIn}, "access_denied", "this environment has no sign-in for this API; set one up or inherit instead")
	}
	name := auth.Credential()
	if name == "" {
		return nil
	}
	item, ok := items[name]
	if !ok {
		return failMissing(Missing{Kind: "credential", Name: name}, "access_denied", "this environment has no credential named %s; add it or inherit instead", name)
	}
	if !coversAPI(item, base) {
		return failMissing(Missing{Kind: "credential-address", Name: name}, "access_denied", "%s was saved for another address; confirm the new one in the TUI to send it with every request", name)
	}
	switch item.In {
	case "header":
		if headers.Get(item.Field) == "" {
			headers.Set(item.Field, "{{secret:"+name+"}}")
		}
	case "query":
		if !query.Has(item.Field) {
			query.Set(item.Field, "{{secret:"+name+"}}")
		}
	}
	return nil
}

// validateEndpointAuth also accepts inherit, which only an endpoint stores.
func validateEndpointAuth(use string) error {
	if use == AuthInherit {
		return nil
	}
	return validateAuthChoice(use)
}

// validateAuthChoice accepts an empty choice (inherit), none, sign-in or
// secret:<name>.
func validateAuthChoice(use string) error {
	switch use {
	case "", AuthNone, AuthSignIn:
		return nil
	}
	if name, ok := strings.CutPrefix(use, authSecret); ok && secretName.MatchString(name) {
		return nil
	}
	return Fail("invalid_input", "auth must be none, sign-in or secret:<name>")
}

// SetEnvironmentAuth chooses what every request to module sends in env:
// none, sign-in or secret:<name>. The sign-in or credential must exist.
func SetEnvironmentAuth(root, env, module, use string) error {
	if use == "" {
		use = AuthNone
	}
	if err := validateAuthChoice(use); err != nil {
		return err
	}
	return locked(root, func() error {
		s, err := load(root)
		if err != nil {
			return err
		}
		e, err := s.Resolve(env)
		if err != nil {
			return err
		}
		a, _, err := readAccess(root, s)
		if err != nil {
			return err
		}
		review, err := resolvedReview(e.Environment, nil)
		if err != nil {
			return err
		}
		switch name := (RequestAuth{Use: use}).Credential(); {
		case use == AuthSignIn && (e.SignIn == nil || e.SignIn.Module != module):
			return Fail("not_found", "%s has no sign-in for this API", e.Name)
		case name != "":
			item, ok := a.Credentials[e.ID][name]
			if !ok {
				return failMissing(Missing{Kind: "credential", Name: name}, "not_found", "%s has no credential named %s", e.Name, name)
			}
			if item.Module != module || !coversAPI(item, review.BaseURLs[module]) {
				return Fail("invalid_input", "%s is not saved for this API's base URL; replace it first", name)
			}
		}
		if e.Auth == nil {
			e.Auth = map[string]string{}
		}
		e.Auth[module] = use
		b, err := yaml.Marshal(e.Environment)
		if err != nil {
			return err
		}
		return commitProtected(root, []Change{{Path: filepath.Join("environments", e.ID+".yaml"), ExpectedRevision: e.Revision, Content: b}}, false, false)
	})
}

// SetEndpointAuth chooses what requests to one endpoint send, whatever the
// environment: none, sign-in or secret:<name>. An empty choice inherits the
// environment's again.
func SetEndpointAuth(root, module, method, path, use string) error {
	if err := validateEndpointAuth(use); err != nil {
		return err
	}
	if strings.TrimSpace(module) == "" || strings.TrimSpace(method) == "" || !strings.HasPrefix(path, "/") {
		return Fail("invalid_input", "endpoint auth needs an API, a method and a path")
	}
	return locked(root, func() error {
		s, err := load(root)
		if err != nil {
			return err
		}
		key := endpointAuthKey(module, method, path)
		if use == "" {
			delete(s.Manifest.EndpointAuth, key)
		} else {
			if s.Manifest.EndpointAuth == nil {
				s.Manifest.EndpointAuth = map[string]string{}
			}
			s.Manifest.EndpointAuth[key] = use
		}
		if len(s.Manifest.EndpointAuth) == 0 {
			s.Manifest.EndpointAuth = nil
		}
		b, err := yaml.Marshal(s.Manifest)
		if err != nil {
			return err
		}
		return commit(root, []Change{{Path: "reqscope.yaml", ExpectedRevision: s.Revision, Content: b}}, false)
	})
}

// public says whether the contract marks an endpoint as needing no auth: an
// empty security list, as OpenAPI writes it and Postman's noauth imports.
func public(ep Endpoint) bool {
	security, ok := ep.Operation["security"].([]any)
	return ok && len(security) == 0
}

// AuthChoices are what a request to module can send in env besides nothing:
// the sign-in when it is for module, then each credential covering the API,
// by name.
func AuthChoices(root, env, module string) ([]string, error) {
	s, err := Load(root)
	if err != nil {
		return nil, err
	}
	e, err := s.Resolve(env)
	if err != nil {
		return nil, err
	}
	review, err := resolvedReview(e.Environment, nil)
	if err != nil {
		return nil, err
	}
	items, err := credentialItems(root, env)
	if err != nil {
		return nil, err
	}
	var out []string
	if e.SignIn != nil && e.SignIn.Module == module {
		out = append(out, AuthSignIn)
	}
	for _, name := range slices.Sorted(maps.Keys(items)) {
		if item := items[name]; item.Module == module && coversAPI(item, review.BaseURLs[module]) {
			out = append(out, AuthSecret(name))
		}
	}
	return out, nil
}

// MoveToBase binds credential name in env to its API's current base URL, so
// it is sent with every request there again. The value is kept; like any
// change to a binding, it revokes the environment's CLI access.
func (c *Credentials) MoveToBase(root, env, name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return locked(root, func() error {
		s, err := load(root)
		if err != nil {
			return err
		}
		e, err := s.Resolve(env)
		if err != nil {
			return err
		}
		review, err := resolvedReview(e.Environment, nil)
		if err != nil {
			return err
		}
		a, p, err := readAccess(root, s)
		if err != nil {
			return err
		}
		item, ok := a.Credentials[e.ID][name]
		if !ok {
			return failMissing(Missing{Kind: "credential", Name: name}, "not_found", "this environment has no credential named %s", name)
		}
		destination := APIAddress(review.BaseURLs[item.Module])
		origin, err := Origin(destination)
		if err != nil || origin != review.Origins[item.Module] || item.In == "body" {
			return Fail("invalid_input", "%s cannot be sent with every request to this API; replace it instead", name)
		}
		item.Destination, item.Destinations = destination, nil
		a.Credentials[e.ID][name] = item
		data, _ := json.Marshal(item)
		a.Bindings[e.ID][name] = Digest(data)
		delete(a.Grants, e.ID)
		return writeAccess(p, a)
	})
}
