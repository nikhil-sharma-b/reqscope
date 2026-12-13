package project

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.yaml.in/yaml/v3"
)

// SignIn is how an environment signs in. It holds no values: the details
// sent to sign in and the tokens that come back live in OS credential
// storage, or in memory for a session-only sign-in.
type SignIn struct {
	Module       string         `json:"module" yaml:"module"`
	Method       string         `json:"method" yaml:"method"`
	Path         string         `json:"path" yaml:"path"`
	ContentType  string         `json:"contentType,omitempty" yaml:"contentType,omitempty"`
	AccessToken  string         `json:"accessToken" yaml:"accessToken"`
	RefreshToken string         `json:"refreshToken,omitempty" yaml:"refreshToken,omitempty"`
	ExpiresIn    string         `json:"expiresIn,omitempty" yaml:"expiresIn,omitempty"`
	Header       string         `json:"header,omitempty" yaml:"header,omitempty"`
	Scheme       string         `json:"scheme,omitempty" yaml:"scheme,omitempty"`
	Refresh      *SignInRefresh `json:"refresh,omitempty" yaml:"refresh,omitempty"`
	Renew        SignInRenew    `json:"renew" yaml:"renew"`
}

// SignInRefresh gets a new access token with the refresh token: as a body
// field when Field is set, otherwise as a bearer Authorization header.
// Fields are fixed values sent with it, such as grant_type.
type SignInRefresh struct {
	Method      string            `json:"method" yaml:"method"`
	Path        string            `json:"path" yaml:"path"`
	ContentType string            `json:"contentType,omitempty" yaml:"contentType,omitempty"`
	Field       string            `json:"field,omitempty" yaml:"field,omitempty"`
	Fields      map[string]string `json:"fields,omitempty" yaml:"fields,omitempty"`
}

// SignInRenew are the rules that keep a sign-in alive.
type SignInRenew struct {
	// BeforeExpiry refreshes a token that expires within 30 seconds before sending.
	BeforeExpiry bool `json:"beforeExpiry" yaml:"beforeExpiry"`
	// On401 renews the sign-in after a 401 and sends the request again, once.
	On401 bool `json:"on401" yaml:"on401"`
	// SignInAgain signs in with the stored details when refreshing can't.
	SignInAgain bool `json:"signInAgain" yaml:"signInAgain"`
}

// HeaderName is the header the access token goes in.
func (s SignIn) HeaderName() string {
	if s.Header == "" {
		return "Authorization"
	}
	return http.CanonicalHeaderKey(s.Header)
}

func (s SignIn) headerValue(token string) string {
	scheme := s.Scheme
	if scheme == "" && s.HeaderName() == "Authorization" {
		scheme = "Bearer"
	}
	if scheme == "" || scheme == "none" {
		return token
	}
	return scheme + " " + token
}

const formType = "application/x-www-form-urlencoded"

var schemeName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]*$`)

// ValidSignInPath says whether p can be a sign-in or refresh path: it starts
// with one slash and has no query, placeholder, space or dot segment.
func ValidSignInPath(p string) bool {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.ContainsAny(p, "?#{}\\ \r\n\t") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." || seg == "." {
			return false
		}
	}
	return true
}

func validSignInType(ct string) bool { return ct == "" || ct == "application/json" || ct == formType }

func validateSignIn(s SignIn) error {
	switch strings.ToUpper(s.Method) {
	case "GET":
		if s.ContentType != "" {
			return Fail("invalid_input", "a GET sign-in sends no details")
		}
	case "POST", "PUT", "PATCH":
	default:
		return Fail("invalid_input", "sign-in method must be GET, POST, PUT or PATCH")
	}
	if strings.TrimSpace(s.Module) == "" || !ValidSignInPath(s.Path) || !validSignInType(s.ContentType) {
		return Fail("invalid_input", "sign-in requires a module, a path such as /auth/login and a JSON or form body")
	}
	if s.AccessToken == "" || !validPointer(s.AccessToken) || !validPointer(s.RefreshToken) || !validPointer(s.ExpiresIn) {
		return Fail("invalid_input", "sign-in token locations must be JSON Pointers such as /accessToken")
	}
	if s.Header != "" {
		switch strings.ToLower(s.Header) {
		case "host", "content-length", "content-type", "cookie", "set-cookie", "transfer-encoding":
			return Fail("invalid_input", "the sign-in can't use the %s header", s.Header)
		}
		if !validHeaderName(s.Header) {
			return Fail("invalid_input", "invalid sign-in header")
		}
	}
	if s.Scheme != "" && !schemeName.MatchString(s.Scheme) {
		return Fail("invalid_input", "invalid sign-in scheme")
	}
	if r := s.Refresh; r != nil {
		switch strings.ToUpper(r.Method) {
		case "GET":
			if r.Field != "" || len(r.Fields) > 0 {
				return Fail("invalid_input", "a GET refresh sends the refresh token as a header")
			}
		case "POST", "PUT", "PATCH":
		default:
			return Fail("invalid_input", "refresh method must be GET, POST, PUT or PATCH")
		}
		if !ValidSignInPath(r.Path) || !validSignInType(r.ContentType) || r.Field != "" && !secretName.MatchString(r.Field) {
			return Fail("invalid_input", "refresh requires a path such as /auth/refresh and a JSON or form body")
		}
		for k, v := range r.Fields {
			if strings.TrimSpace(k) == "" || k == r.Field || strings.ContainsAny(k+v, "\r\n\x00") {
				return Fail("invalid_input", "invalid refresh field")
			}
		}
	}
	return nil
}

// localSignIn is where an environment's sign-in values are kept, and the
// base URL they were made for. Values are never sent anywhere else.
type localSignIn struct {
	Destination string     `json:"destination"`
	Details     string     `json:"details,omitempty"`
	Secrets     []string   `json:"secrets,omitempty"`
	Access      string     `json:"access,omitempty"`
	Refresh     string     `json:"refresh,omitempty"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
	Session     bool       `json:"session,omitempty"`
}

// signInVault holds session-only sign-in values and caches stored ones, so
// a send doesn't wait on the keychain. Scenario runs share their parent's.
type signInVault struct {
	mu     sync.Mutex
	values map[string]string
	renew  sync.Mutex
}

func (c *Credentials) signIns() *signInVault {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.vault == nil {
		c.vault = &signInVault{values: map[string]string{}}
	}
	return c.vault
}

func (c *Credentials) signInGet(key string, session bool) string {
	if key == "" {
		return ""
	}
	v := c.signIns()
	v.mu.Lock()
	defer v.mu.Unlock()
	if value, ok := v.values[key]; ok || session || c.store == nil {
		return value
	}
	value, err := c.store.Get(key)
	if err != nil || value == "" {
		return ""
	}
	v.values[key] = value
	return value
}

func (c *Credentials) signInPut(key, value string, session bool) error {
	if !session && c.store == nil {
		return Fail("credential_unavailable", "the system keychain is unavailable; keep the sign-in for this session only")
	}
	if !session {
		if err := c.store.Set(key, value); err != nil {
			return Fail("credential_unavailable", "the system keychain is unavailable or locked; unlock it, or keep the sign-in for this session only")
		}
	}
	v := c.signIns()
	v.mu.Lock()
	v.values[key] = value
	v.mu.Unlock()
	return nil
}

func (c *Credentials) signInDelete(key string, session bool) {
	if key == "" {
		return
	}
	if !session && c.store != nil {
		_ = c.store.Delete(key)
	}
	v := c.signIns()
	v.mu.Lock()
	delete(v.values, key)
	v.mu.Unlock()
}

func (c *Credentials) forgetSignIn(l localSignIn) {
	for _, key := range []string{l.Details, l.Access, l.Refresh} {
		c.signInDelete(key, l.Session)
	}
}

func newSignInKey() string { return "signin-" + uuid.NewString() }

// SecretSignInField says whether a sign-in detail is a secret, such as a
// password: it is masked when typed and redacted wherever it appears.
func SecretSignInField(name string) bool {
	n := normalizeKey(name)
	for _, s := range []string{"password", "passwd", "passphrase", "secret", "token", "apikey", "privatekey", "credential"} {
		if strings.Contains(n, s) {
			return true
		}
	}
	switch n {
	case "pass", "pwd", "pin", "otp", "totp", "mfacode", "code":
		return true
	}
	return false
}

func secretDetailNames(details map[string]any) []string {
	var out []string
	for name := range details {
		if SecretSignInField(name) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func (c *Credentials) rememberDetails(details map[string]any, secrets []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, name := range secrets {
		if s, ok := details[name].(string); ok {
			c.remember(s)
		}
	}
}

func (c *Credentials) rememberTokens(cfg SignIn, values ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, v := range values {
		if v != "" {
			c.remember(v)
			c.remember(cfg.headerValue(v))
		}
	}
}

// registerSignIn makes stored sign-in values redactable before any output.
func (c *Credentials) registerSignIn(l localSignIn) {
	values := []string{c.signInGet(l.Access, l.Session), c.signInGet(l.Refresh, l.Session)}
	c.rememberTokens(SignIn{}, values...)
	if raw := c.signInGet(l.Details, l.Session); raw != "" {
		var details map[string]any
		if json.Unmarshal([]byte(raw), &details) == nil {
			c.rememberDetails(details, l.Secrets)
		}
	}
}

// signInState is an environment's sign-in as configured and as kept.
type signInState struct {
	envID, envName string
	cfg            *SignIn
	local          localSignIn
	bases          map[string]string
	base           string
}

func (st signInState) moved() bool {
	return st.local.Destination != "" && st.local.Destination != st.base
}

func loadSignInState(root, env string) (signInState, error) {
	var st signInState
	err := locked(root, func() error {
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
		st = signInState{envID: e.ID, envName: e.Name, cfg: e.SignIn, local: a.SignIns[e.ID]}
		if review, err := resolvedReview(e.Environment, a.Bindings[e.ID]); err == nil {
			st.bases = review.BaseURLs
		}
		if st.cfg != nil {
			st.base = st.bases[st.cfg.Module]
		}
		return nil
	})
	return st, err
}

// SignInStatus is an environment's sign-in as a person needs to know it.
type SignInStatus struct {
	// SetUp: the environment says how to sign in.
	SetUp bool `json:"setUp"`
	// Details: Reqscope has the details to sign in again.
	Details bool `json:"details"`
	// SignedIn: requests carry an access token.
	SignedIn  bool       `json:"signedIn"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	// Refresh: an expired token can be refreshed.
	Refresh     bool `json:"refresh"`
	SessionOnly bool `json:"sessionOnly"`
	// Moved: the base URL changed since signing in, so nothing is sent until
	// the person signs in again in the TUI.
	Moved bool `json:"moved"`
}

func (c *Credentials) SignInStatus(root, env string) (SignInStatus, error) {
	st, err := loadSignInState(root, env)
	if err != nil {
		return SignInStatus{}, err
	}
	status := SignInStatus{SetUp: st.cfg != nil, SessionOnly: st.local.Session}
	if st.cfg == nil {
		return status, nil
	}
	status.Moved = st.moved()
	status.Details = c.signInGet(st.local.Details, st.local.Session) != ""
	status.SignedIn = !status.Moved && c.signInGet(st.local.Access, st.local.Session) != ""
	if status.SignedIn {
		status.ExpiresAt = st.local.ExpiresAt
		status.Refresh = st.cfg.Refresh != nil && c.signInGet(st.local.Refresh, st.local.Session) != ""
	}
	return status, nil
}

// SignInField is one value in a sign-in response, described without
// showing anything that could be a token.
type SignInField struct {
	Pointer string `json:"pointer"`
	// Name is the field's place in plain words: data.accessToken.
	Name string `json:"name"`
	// Kind is text or number.
	Kind    string `json:"kind"`
	Preview string `json:"preview"`
}

// SignInAttempt is a sign-in sent while setting it up. The response stays
// inside it: Fields describe it, and the suggested token locations are
// what Reqscope found.
type SignInAttempt struct {
	Fields       []SignInField `json:"fields"`
	AccessToken  string        `json:"accessToken"`
	RefreshToken string        `json:"refreshToken,omitempty"`
	ExpiresIn    string        `json:"expiresIn,omitempty"`
	// ExpiresAt is when the found access token expires, when known.
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	env, base string
	cfg       SignIn
	details   map[string]any
	secrets   []string
	session   bool
	body      any
	at        time.Time
}

// TrySignIn sends details to the sign-in request cfg names (its module,
// method, path and content type) and reports what came back. Nothing is
// kept until FinishSignIn. It is for the TUI only.
func (c *Credentials) TrySignIn(ctx context.Context, root, env string, cfg SignIn, details map[string]any, sessionOnly bool) (*SignInAttempt, error) {
	cfg.Method = strings.ToUpper(cfg.Method)
	probe := cfg
	probe.AccessToken, probe.RefreshToken, probe.ExpiresIn, probe.Refresh = "/token", "", "", nil
	if err := validateSignIn(probe); err != nil {
		return nil, err
	}
	if cfg.Method == "GET" && len(details) > 0 {
		return nil, Fail("invalid_input", "a GET sign-in sends no details")
	}
	secrets := secretDetailNames(details)
	c.rememberDetails(details, secrets)
	st, err := loadSignInState(root, env)
	if err != nil {
		return nil, err
	}
	st.cfg, st.base = &cfg, st.bases[cfg.Module]
	body, ct, err := encodeSignInBody(cfg.ContentType, details)
	if err != nil {
		return nil, err
	}
	at := time.Now()
	parsed, err := c.authCall(ctx, root, st, true, cfg.Method, cfg.Path, ct, body, nil)
	if err != nil {
		return nil, err
	}
	access, refresh, expires := detectTokens(parsed)
	c.rememberTokens(cfg, stringAt(parsed, access), stringAt(parsed, refresh))
	fields := signInFields(parsed)
	for i := range fields {
		fields[i].Preview = c.Sanitize(fields[i].Preview)
	}
	attempt := &SignInAttempt{Fields: fields, AccessToken: access, RefreshToken: refresh, ExpiresIn: expires,
		env: st.envID, base: st.base, cfg: cfg, details: details, secrets: secrets, session: sessionOnly, body: parsed, at: at}
	if access != "" {
		found := cfg
		found.AccessToken, found.RefreshToken, found.ExpiresIn = access, refresh, expires
		if t, err := c.readTokens(parsed, found, at, false); err == nil {
			attempt.ExpiresAt = t.expires
		}
	}
	return attempt, nil
}

// FinishSignIn keeps an attempt's sign-in: choice says where the tokens are,
// how to refresh and which rules renew it; the attempt's request stays. It
// writes the environment's sign-in and keeps the details and tokens.
func (c *Credentials) FinishSignIn(root string, a *SignInAttempt, choice SignIn) error {
	if a == nil || a.body == nil {
		return Fail("invalid_input", "sign in first")
	}
	cfg := choice
	cfg.Module, cfg.Method, cfg.Path, cfg.ContentType = a.cfg.Module, a.cfg.Method, a.cfg.Path, a.cfg.ContentType
	if err := validateSignIn(cfg); err != nil {
		return err
	}
	tokens, err := c.readTokens(a.body, cfg, a.at, false)
	if err != nil {
		return err
	}
	details, _ := json.Marshal(a.details)
	return locked(root, func() error {
		s, err := load(root)
		if err != nil {
			return err
		}
		e, err := s.Resolve(a.env)
		if err != nil {
			return err
		}
		acc, path, err := readAccess(root, s)
		if err != nil {
			return err
		}
		review, err := resolvedReview(e.Environment, acc.Bindings[e.ID])
		if err != nil {
			return err
		}
		if review.BaseURLs[cfg.Module] != a.base {
			return Fail("conflict", "%s's address changed while signing in; sign in again", e.Name)
		}
		next := localSignIn{Destination: a.base, Secrets: a.secrets, Session: a.session, ExpiresAt: tokens.expires,
			Details: newSignInKey(), Access: newSignInKey()}
		if tokens.refresh != "" {
			next.Refresh = newSignInKey()
		}
		if err := c.putSignIn(next, string(details), tokens); err != nil {
			return err
		}
		e.SignIn = &cfg
		b, err := yaml.Marshal(e.Environment)
		if err == nil {
			err = commitProtected(root, []Change{{Path: filepath.Join("environments", e.ID+".yaml"), ExpectedRevision: e.Revision, Content: b}}, false, false)
		}
		if err == nil {
			if acc.SignIns == nil {
				acc.SignIns = map[string]localSignIn{}
			}
			old := acc.SignIns[e.ID]
			acc.SignIns[e.ID] = next
			if err = writeAccess(path, acc); err == nil {
				c.forgetSignIn(old)
				return nil
			}
		}
		c.forgetSignIn(next)
		return err
	})
}

// putSignIn keeps details (when given) and tokens under l's keys, undoing
// what it wrote when one fails.
func (c *Credentials) putSignIn(l localSignIn, details string, t signInTokens) error {
	var written []string
	put := func(key, value string) error {
		if key == "" || value == "" {
			return nil
		}
		if err := c.signInPut(key, value, l.Session); err != nil {
			for _, k := range written {
				c.signInDelete(k, l.Session)
			}
			return err
		}
		written = append(written, key)
		return nil
	}
	if err := put(l.Details, details); err != nil {
		return err
	}
	if err := put(l.Access, t.access); err != nil {
		return err
	}
	return put(l.Refresh, t.refresh)
}

// SignInAgain signs in with the stored details. Only the TUI may sign in at
// a base URL that changed since the last sign-in (rebind); the person has
// just chosen to.
func (c *Credentials) SignInAgain(ctx context.Context, root, env string, rebind bool) (SignInStatus, error) {
	st, err := loadSignInState(root, env)
	if err != nil {
		return SignInStatus{}, err
	}
	if st.cfg == nil {
		return SignInStatus{}, Fail("not_found", "%s has no sign-in; set it up in the TUI", st.envName)
	}
	if err := c.signInWithDetails(ctx, root, st, rebind, rebind); err != nil {
		return SignInStatus{}, err
	}
	return c.SignInStatus(root, env)
}

// SignOut forgets the tokens. The details stay, so signing in again needs
// no typing.
func (c *Credentials) SignOut(root, env string) error {
	return c.changeLocalSignIn(root, env, func(l *localSignIn) bool {
		c.signInDelete(l.Access, l.Session)
		c.signInDelete(l.Refresh, l.Session)
		l.Access, l.Refresh, l.ExpiresAt = "", "", nil
		return true
	})
}

// RemoveSignIn forgets everything: the environment's sign-in, its details
// and its tokens.
func (c *Credentials) RemoveSignIn(root, env string) error {
	return locked(root, func() error {
		s, err := load(root)
		if err != nil {
			return err
		}
		e, err := s.Resolve(env)
		if err != nil {
			return err
		}
		acc, path, err := readAccess(root, s)
		if err != nil {
			return err
		}
		if e.SignIn != nil {
			e.SignIn = nil
			b, err := yaml.Marshal(e.Environment)
			if err != nil {
				return err
			}
			if err := commitProtected(root, []Change{{Path: filepath.Join("environments", e.ID+".yaml"), ExpectedRevision: e.Revision, Content: b}}, false, false); err != nil {
				return err
			}
		}
		if l, ok := acc.SignIns[e.ID]; ok {
			c.forgetSignIn(l)
			delete(acc.SignIns, e.ID)
			return writeAccess(path, acc)
		}
		return nil
	})
}

// changeLocalSignIn edits the environment's kept sign-in under the lock.
func (c *Credentials) changeLocalSignIn(root, env string, change func(*localSignIn) bool) error {
	return locked(root, func() error {
		s, err := load(root)
		if err != nil {
			return err
		}
		e, err := s.Resolve(env)
		if err != nil {
			return err
		}
		acc, path, err := readAccess(root, s)
		if err != nil {
			return err
		}
		l, ok := acc.SignIns[e.ID]
		if !ok || !change(&l) {
			return nil
		}
		acc.SignIns[e.ID] = l
		return writeAccess(path, acc)
	})
}

type signInTokens struct {
	access, refresh string
	expires         *time.Time
}

// readTokens finds the tokens in a sign-in or refresh response: where cfg
// says, else where they usually are, since refresh responses can differ.
func (c *Credentials) readTokens(body any, cfg SignIn, at time.Time, refreshing bool) (signInTokens, error) {
	access, refresh, expires := detectTokens(body)
	var t signInTokens
	if t.access = stringAt(body, cfg.AccessToken); t.access == "" && refreshing {
		t.access = stringAt(body, access)
	}
	if cfg.RefreshToken != "" {
		if t.refresh = stringAt(body, cfg.RefreshToken); t.refresh == "" && refreshing {
			t.refresh = stringAt(body, refresh)
		}
	}
	c.rememberTokens(cfg, t.access, t.refresh)
	if t.access == "" {
		return t, Fail("sign_in_failed", "the response has no access token at %s", displayName(cfg.AccessToken))
	}
	if cfg.ExpiresIn != "" {
		if v, ok := pointerValue(body, cfg.ExpiresIn); ok {
			t.expires = expiryOf(v, at)
		}
	} else if expires != "" {
		v, _ := pointerValue(body, expires)
		t.expires = expiryOf(v, at)
	}
	if t.expires == nil {
		t.expires = jwtExpiry(t.access)
	}
	return t, nil
}

// signInWithDetails sends the stored details and keeps the new tokens.
func (c *Credentials) signInWithDetails(ctx context.Context, root string, st signInState, interactive, rebind bool) error {
	if st.moved() && !rebind {
		return Fail("access_denied", "%s points somewhere new since you signed in; sign in again in the TUI to send your details there", st.envName)
	}
	raw := c.signInGet(st.local.Details, st.local.Session)
	if raw == "" && st.local.Session {
		return Fail("credential_unavailable", "the sign-in for %s is kept for one TUI session only, so it can't be used here; sign in again in the TUI", st.envName)
	}
	if raw == "" {
		return Fail("credential_unavailable", "Reqscope no longer has your sign-in details for %s; sign in again in the TUI", st.envName)
	}
	d := json.NewDecoder(strings.NewReader(raw))
	d.UseNumber()
	var details map[string]any
	if err := d.Decode(&details); err != nil {
		return Fail("storage_error", "stored sign-in details are unreadable; sign in again in the TUI")
	}
	c.rememberDetails(details, st.local.Secrets)
	body, ct, err := encodeSignInBody(st.cfg.ContentType, details)
	if err != nil {
		return err
	}
	at := time.Now()
	parsed, err := c.authCall(ctx, root, st, interactive, st.cfg.Method, st.cfg.Path, ct, body, nil)
	if err != nil {
		return err
	}
	tokens, err := c.readTokens(parsed, *st.cfg, at, false)
	if err != nil {
		return err
	}
	return c.keepTokens(root, st, tokens, rebind, false)
}

// refreshSignIn gets a new access token with the refresh token.
func (c *Credentials) refreshSignIn(ctx context.Context, root string, st signInState, interactive bool) error {
	r := st.cfg.Refresh
	token := c.signInGet(st.local.Refresh, st.local.Session)
	if r == nil || token == "" {
		return Fail("not_found", "there is no refresh token")
	}
	if st.moved() {
		return Fail("access_denied", "%s points somewhere new since you signed in", st.envName)
	}
	header := http.Header{}
	fields := map[string]any{}
	for k, v := range r.Fields {
		fields[k] = v
	}
	if r.Field == "" {
		header.Set("Authorization", "Bearer "+token)
	} else {
		fields[r.Field] = token
	}
	var body []byte
	ct := r.ContentType
	if len(fields) > 0 {
		var err error
		if body, ct, err = encodeSignInBody(r.ContentType, fields); err != nil {
			return err
		}
	}
	at := time.Now()
	parsed, err := c.authCall(ctx, root, st, interactive, strings.ToUpper(r.Method), r.Path, ct, body, header)
	if err != nil {
		return err
	}
	tokens, err := c.readTokens(parsed, *st.cfg, at, true)
	if err != nil {
		return err
	}
	return c.keepTokens(root, st, tokens, false, true)
}

// keepTokens stores new tokens for the sign-in st was loaded from. A
// refresh that returns no refresh token keeps the old one.
func (c *Credentials) keepTokens(root string, st signInState, t signInTokens, rebind, refreshing bool) error {
	var stored localSignIn
	err := c.changeLocalSignIn(root, st.envID, func(l *localSignIn) bool {
		if l.Details != st.local.Details {
			return false
		}
		if l.Access == "" {
			l.Access = newSignInKey()
		}
		switch {
		case t.refresh != "" && l.Refresh == "":
			l.Refresh = newSignInKey()
		case t.refresh == "" && !refreshing:
			c.signInDelete(l.Refresh, l.Session)
			l.Refresh = ""
		}
		if rebind {
			l.Destination = st.base
		}
		l.ExpiresAt = t.expires
		stored = *l
		return true
	})
	if err != nil {
		return err
	}
	if stored.Access == "" {
		return Fail("conflict", "the sign-in for %s changed meanwhile; sign in again", st.envName)
	}
	return c.putSignIn(localSignIn{Access: stored.Access, Refresh: stored.Refresh, Session: stored.Session}, "", t)
}

// renew gets a fresh access token by the rules: refresh when it can, then
// sign in again when allowed. failed is the token that was just refused,
// so a token another send renewed meanwhile is used instead. It says which
// way worked: refreshed or signed-in.
func (c *Credentials) renew(ctx context.Context, root, env string, interactive bool, failed string) (string, error) {
	v := c.signIns()
	v.renew.Lock()
	defer v.renew.Unlock()
	st, err := loadSignInState(root, env)
	if err != nil {
		return "", err
	}
	if st.cfg == nil || st.local.Access == "" {
		return "", Fail("sign_in_needed", "you're not signed in to %s", st.envName)
	}
	if current := c.signInGet(st.local.Access, st.local.Session); failed != "" && current != "" && current != failed {
		return "refreshed", nil
	}
	var problem error
	if st.cfg.Refresh != nil && st.local.Refresh != "" {
		if problem = c.refreshSignIn(ctx, root, st, interactive); problem == nil {
			return "refreshed", nil
		}
	}
	if st.cfg.Renew.SignInAgain && st.local.Details != "" {
		if problem = c.signInWithDetails(ctx, root, st, interactive, false); problem == nil {
			return "signed-in", nil
		}
	}
	if problem == nil {
		return "", Fail("sign_in_needed", "your sign-in to %s has expired; sign in again", st.envName)
	}
	return "", Fail("sign_in_needed", "your sign-in to %s has expired and couldn't be renewed: %s", st.envName, strings.TrimSuffix(problem.Error(), "."))
}

// authCall sends a sign-in or refresh request to the sign-in's base URL,
// without following redirects. Its response stays here: callers read tokens
// from it and never show it.
func (c *Credentials) authCall(ctx context.Context, root string, st signInState, interactive bool, method, path, contentType string, body []byte, header http.Header) (any, error) {
	if st.base == "" {
		return nil, Fail("access_denied", "%s has no address for %s; set its base URL first", st.envName, st.cfg.Module)
	}
	target := strings.TrimRight(st.base, "/") + path
	if _, err := requestAccess(root, st.envID, st.cfg.Module, target, interactive); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, Fail("invalid_input", "invalid sign-in request")
	}
	for k, v := range header {
		req.Header[k] = v
	}
	req.Header.Set("Accept", "application/json")
	if len(body) > 0 {
		req.Header.Set("Content-Type", contentType)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DisableKeepAlives = true
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, c.SanitizeError(transportError(ctx, err))
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	parsed, parseErr := jsonValue(string(b))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		if parseErr == nil {
			// Tokens in an error body are still tokens.
			access, refresh, _ := detectTokens(parsed)
			c.rememberTokens(SignIn{}, stringAt(parsed, access), stringAt(parsed, refresh))
		}
		text := fmt.Sprintf("the server answered %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
		if m := serverMessage(parsed); m != "" {
			text += ": " + m
		}
		return nil, Fail("sign_in_failed", "%s", c.Sanitize(text))
	}
	if parseErr != nil {
		return nil, Fail("sign_in_failed", "the response isn't JSON, so Reqscope can't find a token in it")
	}
	return parsed, nil
}

// sentenceCase starts text with a capital and ends it with a full stop.
func sentenceCase(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return text
	}
	r, n := utf8.DecodeRuneInString(text)
	text = strings.ToUpper(string(r)) + text[n:]
	if !strings.HasSuffix(text, ".") {
		text += "."
	}
	return text
}

// serverMessage is the error message a JSON error body gives, if any.
func serverMessage(body any) string {
	obj, _ := body.(map[string]any)
	for _, k := range []string{"message", "error_description", "detail", "error", "title"} {
		switch x := obj[k].(type) {
		case string:
			if s := strings.TrimSpace(x); s != "" {
				return clipText(s, 120)
			}
		case map[string]any:
			if s, ok := x["message"].(string); ok && strings.TrimSpace(s) != "" {
				return clipText(strings.TrimSpace(s), 120)
			}
		}
	}
	return ""
}

func clipText(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

func encodeSignInBody(contentType string, fields map[string]any) ([]byte, string, error) {
	if len(fields) == 0 {
		// A sign-in that takes no details sends no body.
		return nil, "", nil
	}
	if contentType == formType {
		v := url.Values{}
		for k, x := range fields {
			switch s := x.(type) {
			case string:
				v.Set(k, s)
			case nil:
				v.Set(k, "")
			default:
				b, _ := json.Marshal(s)
				v.Set(k, string(b))
			}
		}
		return []byte(v.Encode()), formType, nil
	}
	b, err := json.Marshal(fields)
	if err != nil {
		return nil, "", Fail("invalid_input", "sign-in details must be JSON values")
	}
	return b, "application/json", nil
}

func normalizeKey(k string) string {
	return strings.ToLower(strings.NewReplacer("_", "", "-", "", " ", "").Replace(k))
}

var (
	accessNames  = []string{"accesstoken", "token", "jwt", "authtoken", "sessiontoken", "bearertoken", "apitoken", "authorizationtoken", "idtoken", "session", "sessionid", "sessionkey"}
	refreshNames = []string{"refreshtoken"}
	expiryNames  = []string{"expiresin", "expires", "expiresat", "expiry", "expiration", "exp"}
)

// detectTokens finds where a sign-in response usually keeps its access
// token, refresh token and expiry, at the shallowest level they appear.
func detectTokens(body any) (access, refresh, expires string) {
	text := func(v any) bool { s, ok := v.(string); return ok && validToken(s) }
	access = findKey(body, accessNames, text)
	refresh = findKey(body, refreshNames, text)
	expires = findKey(body, expiryNames, func(v any) bool { return expiryOf(v, time.Now()) != nil })
	return
}

func findKey(body any, names []string, want func(any) bool) string {
	type node struct {
		v       any
		pointer string
	}
	level := []node{{body, ""}}
	for depth := 0; depth < 4 && len(level) > 0; depth++ {
		best, rank := "", len(names)
		var next []node
		for _, n := range level {
			obj, ok := n.v.(map[string]any)
			if !ok {
				continue
			}
			for _, k := range slices.Sorted(maps.Keys(obj)) {
				p := n.pointer + "/" + pointerToken(k)
				if i := slices.Index(names, normalizeKey(k)); i >= 0 && i < rank && want(obj[k]) {
					best, rank = p, i
				}
				next = append(next, node{obj[k], p})
			}
		}
		if best != "" {
			return best
		}
		level = next
	}
	return ""
}

func validToken(s string) bool { return s != "" && !strings.ContainsAny(s, "\r\n\x00") }

func stringAt(body any, pointer string) string {
	if pointer == "" {
		return ""
	}
	v, ok := pointerValue(body, pointer)
	s, isString := v.(string)
	if !ok || !isString || !validToken(s) {
		return ""
	}
	return s
}

// expiryOf reads an expiry: seconds from now, a Unix time in seconds or
// milliseconds, or an RFC 3339 time.
func expiryOf(v any, now time.Time) *time.Time {
	var n float64
	switch x := v.(type) {
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			return nil
		}
		n = f
	case float64:
		n = x
	case string:
		if f, err := strconv.ParseFloat(x, 64); err == nil {
			n = f
		} else if t, err := time.Parse(time.RFC3339, x); err == nil {
			t = t.UTC()
			return &t
		} else {
			return nil
		}
	default:
		return nil
	}
	if n <= 0 {
		return nil
	}
	var t time.Time
	switch {
	case n > 1e12:
		t = time.UnixMilli(int64(n))
	case n > 1e9:
		t = time.Unix(int64(n), 0)
	default:
		t = now.Add(time.Duration(n * float64(time.Second)))
	}
	t = t.UTC()
	return &t
}

// jwtExpiry is a JWT's exp claim, read without checking its signature: it
// only decides when to refresh.
func jwtExpiry(token string) *time.Time {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return nil
	}
	var claims struct {
		Exp json.Number `json:"exp"`
	}
	if json.Unmarshal(b, &claims) != nil || claims.Exp == "" {
		return nil
	}
	f, err := claims.Exp.Float64()
	if err != nil || f <= 0 {
		return nil
	}
	t := time.Unix(int64(f), 0).UTC()
	return &t
}

// displayName is a JSON Pointer in plain words: /data/accessToken is
// data.accessToken.
func displayName(pointer string) string {
	if pointer == "" {
		return "the whole response"
	}
	parts := strings.Split(strings.TrimPrefix(pointer, "/"), "/")
	for i, p := range parts {
		parts[i] = strings.NewReplacer("~1", "/", "~0", "~").Replace(p)
	}
	return strings.Join(parts, ".")
}

// signInFields lists a response's text and number fields. Text longer than
// a short word is masked, since it may be a token.
func signInFields(body any) []SignInField {
	var out []SignInField
	var walk func(v any, pointer string, depth int)
	walk = func(v any, pointer string, depth int) {
		switch x := v.(type) {
		case map[string]any:
			if depth > 4 {
				return
			}
			for _, k := range slices.Sorted(maps.Keys(x)) {
				walk(x[k], pointer+"/"+pointerToken(k), depth+1)
			}
		case string:
			preview := x
			if n := utf8.RuneCountInString(x); n > 10 {
				preview = fmt.Sprintf("•••• %d characters", n)
			}
			out = append(out, SignInField{Pointer: pointer, Name: displayName(pointer), Kind: "text", Preview: preview})
		case json.Number:
			out = append(out, SignInField{Pointer: pointer, Name: displayName(pointer), Kind: "number", Preview: x.String()})
		}
	}
	walk(body, "", 0)
	return out
}

// underBase says whether target is at or beneath base: the same origin and
// a path inside base's path.
func underBase(base, target string) bool {
	if base == "" {
		return false
	}
	bo, err := Origin(base)
	if err != nil {
		return false
	}
	to, err := Origin(target)
	if err != nil || bo != to {
		return false
	}
	bu, _ := url.Parse(base)
	tu, _ := url.Parse(target)
	prefix := strings.TrimRight(bu.EscapedPath(), "/")
	path := tu.EscapedPath()
	return prefix == "" || path == prefix || strings.HasPrefix(path, prefix+"/")
}

// SignInNote says what the environment's sign-in did for a send.
type SignInNote struct {
	// Sent: the request carried the access token.
	Sent bool `json:"sent,omitempty"`
	// Renewed is refreshed or signed-in when the sign-in was renewed first.
	Renewed string `json:"renewed,omitempty"`
	// Problem says, after a 401, why the sign-in didn't help.
	Problem string `json:"problem,omitempty"`
}

// appliedSignIn is the sign-in a send carries.
type appliedSignIn struct {
	header, value, token, key, base string
	renewed, problem                string
	on401                           bool
	envName                         string
}

// applySignIn is the sign-in for a request under the signed-in base URL
// that doesn't set the header itself, renewing a token about to expire
// first. It is nil when the sign-in has nothing to do with the request.
func (c *Credentials) applySignIn(ctx context.Context, root, env string, target string, header http.Header, interactive, retried bool) *appliedSignIn {
	st, err := loadSignInState(root, env)
	if err != nil || st.cfg == nil || !underBase(st.base, target) || header.Get(st.cfg.HeaderName()) != "" {
		return nil
	}
	a := &appliedSignIn{header: st.cfg.HeaderName(), base: st.base, envName: st.envName}
	switch token := c.signInGet(st.local.Access, st.local.Session); {
	case st.moved():
		a.problem = st.envName + " points somewhere new since you signed in. Sign in again."
		return a
	case token == "":
		a.problem = "You're not signed in to " + st.envName + "."
		return a
	default:
		a.token = token
	}
	a.on401 = st.cfg.Renew.On401 && !retried
	if !retried && st.cfg.Renew.BeforeExpiry && st.local.ExpiresAt != nil && time.Now().Add(30*time.Second).After(*st.local.ExpiresAt) {
		if how, err := c.renew(ctx, root, env, interactive, ""); err == nil {
			a.renewed = how
			if next, err := loadSignInState(root, env); err == nil {
				if token := c.signInGet(next.local.Access, next.local.Session); token != "" {
					a.token, st = token, next
				}
			}
		}
	}
	a.key, a.value = st.local.Access, st.cfg.headerValue(a.token)
	return a
}

// credential is the sign-in as a credential the send used, so redirects,
// redaction and echo checks treat it like one.
func (c *Credentials) signInCredential(a *appliedSignIn) localCredential {
	item := localCredential{CredentialBinding: CredentialBinding{Name: "sign-in", Kind: "bearer", Destination: a.base, In: "header", Field: a.header}, Key: a.key, signIn: true}
	c.mu.Lock()
	c.rememberValue(item, a.token)
	c.remember(a.value)
	c.mu.Unlock()
	return item
}

// note is what to say about the sign-in for a response with status.
func (a *appliedSignIn) note(status int) *SignInNote {
	n := &SignInNote{Sent: a.token != "", Renewed: a.renewed}
	if status == http.StatusUnauthorized {
		n.Problem = a.problem
		if n.Problem == "" {
			n.Problem = "The server refused your sign-in to " + a.envName + "."
		}
	}
	if !n.Sent && n.Renewed == "" && n.Problem == "" {
		return nil
	}
	return n
}

// signInPointers are the token fields to hide in a response to the
// environment's own sign-in or refresh request, sent by hand.
func signInPointers(e Environment, body any, method, destination string) []string {
	cfg := e.SignIn
	if cfg == nil {
		return nil
	}
	review, err := resolvedReview(e, nil)
	if err != nil {
		return nil
	}
	base := strings.TrimRight(review.BaseURLs[cfg.Module], "/")
	if base == "" {
		return nil
	}
	is := func(m, path string) bool {
		return strings.EqualFold(m, method) && base+path == strings.TrimRight(destination, "/")
	}
	if !is(cfg.Method, cfg.Path) && (cfg.Refresh == nil || !is(cfg.Refresh.Method, cfg.Refresh.Path)) {
		return nil
	}
	access, refresh, _ := detectTokens(body)
	var out []string
	for _, p := range []string{cfg.AccessToken, cfg.RefreshToken, access, refresh} {
		if p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}
