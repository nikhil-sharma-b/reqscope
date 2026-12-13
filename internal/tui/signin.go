package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

// Sign-in (v2 04): an environment signs in once and every request to its
// API carries the access token. Setting it up asks only what Reqscope can't
// work out for itself: which request signs in, and the person's details.

const formMedia = "application/x-www-form-urlencoded"

var allRenewals = project.SignInRenew{BeforeExpiry: true, On401: true, SignInAgain: true}

// signInFlow carries a sign-in being set up across its screens.
type signInFlow struct {
	env     project.Resource
	cfg     project.SignIn
	names   []string
	kinds   map[string]string
	samples map[string]string
	values  map[string]string
	session bool
	attempt *project.SignInAttempt
	choice  project.SignIn
	// keep is the sign-in being changed: its token fields, refresh and
	// rules stay.
	keep *project.SignIn
	// refreshName is the refresh request in words: POST /auth/refresh.
	refreshName string
}

// signInStatus is an environment's sign-in, read once until something
// changes it.
func (m *Model) signInStatus(envID string) project.SignInStatus {
	if envID == "" || m.root == "" {
		return project.SignInStatus{}
	}
	if s, ok := m.signedIn[envID]; ok {
		return s
	}
	s, _ := m.credentials.SignInStatus(m.root, envID)
	if m.signedIn == nil {
		m.signedIn = map[string]project.SignInStatus{}
	}
	m.signedIn[envID] = s
	return s
}

// forgetAuth drops the sign-in states and request auths read so far, so the
// next draw reads them again.
func (m *Model) forgetAuth() { m.signedIn, m.auths = nil, nil }

// signInText is a sign-in's state in a few words.
func (m *Model) signInText(s project.SignInStatus) string {
	switch {
	case !s.SetUp:
		return "not set up"
	case s.Moved:
		return "▲ the address changed: sign in again"
	case !s.SignedIn:
		return "signed out"
	case s.ExpiresAt == nil:
		return "signed in"
	}
	left := s.ExpiresAt.Sub(m.clock())
	if left <= 0 {
		return "signed in · token expired"
	}
	return "signed in · expires in " + roughDuration(left)
}

// roughDuration reads as people say it: 40 s, 12 min, 3 h, 2 days.
func roughDuration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h", int(d.Hours()))
	}
	return fmt.Sprintf("%d days", int(d.Hours()/24))
}

// openSignIn sets up the environment's sign-in, or opens its menu once it
// has one. envID empty means the environment in use.
func (m *Model) openSignIn(envID string) {
	if envID == "" {
		envID = m.data.activeEnv
	}
	e, ok := m.envByID(envID)
	if !ok {
		m.modal = m.envPicker("Choose the environment to sign in to, then choose Sign in… again.")
		return
	}
	m.forgetAuth()
	if status := m.signInStatus(e.ID); status.SetUp && e.SignIn != nil {
		m.modal = m.signInMenu(e, status)
		return
	}
	m.pickSignInRequest(e)
}

// signInScore ranks how likely an endpoint signs in: 0 for not at all.
func signInScore(ep *project.Endpoint) int {
	summary, _ := ep.Operation["summary"].(string)
	opID, _ := ep.Operation["operationId"].(string)
	text := strings.ToLower(ep.Path + " " + summary + " " + opID)
	for _, word := range []string{"refresh", "logout", "log out", "signout", "sign-out", "sign out", "register", "signup", "sign-up", "sign up", "reset", "forgot", "verify"} {
		if strings.Contains(text, word) {
			return 0
		}
	}
	for score, words := range map[int][]string{3: {"login", "log in", "signin", "sign-in", "sign_in", "sign in"}, 2: {"authenticate", "session", "token"}, 1: {"auth"}} {
		for _, w := range words {
			if strings.Contains(text, w) {
				return score
			}
		}
	}
	return 0
}

// signInEndpoints are the requests that could sign in to e: those with a
// body, on an API e has an address for, likeliest first.
func (m *Model) signInEndpoints(e project.Resource) (likely, rest []*project.Endpoint) {
	for _, ep := range m.data.endpoints {
		switch ep.Method {
		case "POST", "PUT", "PATCH":
		default:
			continue
		}
		if strings.TrimSpace(e.BaseURLs[ep.ModuleID]) == "" {
			continue
		}
		if signInScore(ep) > 0 {
			likely = append(likely, ep)
		} else {
			rest = append(rest, ep)
		}
	}
	sort.Slice(likely, func(i, j int) bool {
		if a, b := signInScore(likely[i]), signInScore(likely[j]); a != b {
			return a > b
		}
		return likely[i].Path < likely[j].Path
	})
	sort.Slice(rest, func(i, j int) bool { return rest[i].Path+rest[i].Method < rest[j].Path+rest[j].Method })
	return likely, rest
}

// pickSignInRequest asks which request signs in.
func (m *Model) pickSignInRequest(e project.Resource) {
	likely, rest := m.signInEndpoints(e)
	c := &choiceModal{title: "Sign in to " + e.Name, enterLabel: "choose",
		lines: []string{"Which request signs you in?", quiet.Render("Reqscope sends it with your details, keeps the token it gets back, and adds it to every request to " + e.Name + ".")}}
	add := func(ep *project.Endpoint, gap bool) {
		summary, _ := ep.Operation["summary"].(string)
		c.options = append(c.options, choiceOption{label: ep.Method + " " + ep.Path, meta: summary, gap: gap,
			run: func(m *Model) tea.Cmd { m.startSignIn(e, ep, ""); return nil }})
	}
	for _, ep := range likely {
		add(ep, false)
	}
	for i, ep := range rest {
		add(ep, i == 0 && len(likely) > 0)
	}
	c.options = append(c.options, choiceOption{label: "Type its path…", gap: len(c.options) > 0, run: func(m *Model) tea.Cmd {
		m.modal = &promptModal{title: "Sign in to " + e.Name, label: "next", input: newInput("", "/auth/login"),
			note: []string{"The path of the request that signs you in. Reqscope sends it as a POST to " + e.Name + "."},
			submit: func(m *Model, path string) (tea.Cmd, error) {
				path = "/" + strings.TrimLeft(strings.TrimSpace(path), "/")
				if path == "/" {
					return nil, project.Fail("invalid_input", "type the path, such as /auth/login")
				}
				m.startSignIn(e, nil, path)
				return nil, nil
			}}
		return nil
	}})
	m.modal = c.open()
}

// startSignIn opens the details form for the request that signs in: the
// endpoint picked, or a typed path.
func (m *Model) startSignIn(e project.Resource, ep *project.Endpoint, path string) {
	f := &signInFlow{env: e, values: map[string]string{}}
	if ep != nil {
		f.cfg = project.SignIn{Module: ep.ModuleID, Method: ep.Method, Path: ep.Path}
		f.cfg.ContentType, f.names, f.kinds, f.samples = signInDetails(*ep)
	} else {
		// A typed path has no contract to say what it takes.
		f.cfg = project.SignIn{Module: m.headerModule(e), Method: "POST", Path: path}
		f.names = []string{"username", "password"}
	}
	m.modal = m.signInForm(f)
}

// signInDetails are the fields a sign-in request's body takes, from its
// contract: their names, kinds and example values.
func signInDetails(ep project.Endpoint) (contentType string, names []string, kinds, samples map[string]string) {
	kinds, samples = map[string]string{}, map[string]string{}
	d, fields := project.EndpointDraft(ep)
	if d.ContentType == formMedia {
		contentType = formMedia
		for _, f := range fields {
			if f.In == "form" {
				names = append(names, f.Name)
				if f.Suggestion != nil {
					samples[f.Name] = fmt.Sprint(f.Suggestion)
				}
			}
		}
		return
	}
	sample, _ := project.BodySample(ep).(map[string]any)
	for _, name := range sortedKeys(sample) {
		switch v := sample[name].(type) {
		case bool:
			kinds[name], samples[name] = "boolean", strconv.FormatBool(v)
		case float64, int, int64, json.Number:
			kinds[name], samples[name] = "number", fmt.Sprint(v)
		case string:
			samples[name] = v
		case nil:
		default:
			continue
		}
		names = append(names, name)
	}
	// Who you are before how you prove it: email or username, then password.
	sort.SliceStable(names, func(i, j int) bool {
		return !project.SecretSignInField(names[i]) && project.SecretSignInField(names[j])
	})
	return
}

// detailLabel names a body field for people: rememberMe is Remember me.
func detailLabel(name string) string {
	var words []string
	var word []rune
	flush := func() {
		if len(word) > 0 {
			words = append(words, strings.ToLower(string(word)))
			word = nil
		}
	}
	for _, r := range name {
		switch {
		case r == '_' || r == '-' || r == ' ':
			flush()
		case unicode.IsUpper(r) && len(word) > 0 && !unicode.IsUpper(word[len(word)-1]):
			flush()
			word = append(word, r)
		default:
			word = append(word, r)
		}
	}
	flush()
	if len(words) == 0 {
		return name
	}
	text := strings.Join(words, " ")
	return strings.ToUpper(text[:1]) + text[1:]
}

// details are the typed values, as the contract types them; empty ones are
// left out.
func (f *signInFlow) details() map[string]any {
	out := map[string]any{}
	for _, name := range f.names {
		v := f.values[name]
		if v == "" {
			continue
		}
		switch f.kinds[name] {
		case "boolean":
			if b, err := strconv.ParseBool(v); err == nil {
				out[name] = b
				continue
			}
		case "number":
			if json.Valid([]byte(v)) {
				out[name] = json.Number(v)
				continue
			}
		}
		out[name] = v
	}
	return out
}

// signInForm asks for the details the sign-in request sends.
func (m *Model) signInForm(f *signInFlow) *formModal {
	var fields []*formField
	for _, name := range f.names {
		hint := f.samples[name]
		if project.SecretSignInField(name) {
			hint = ""
		}
		in := newInput(f.values[name], hint)
		in.mask = project.SecretSignInField(name)
		fields = append(fields, &formField{label: detailLabel(name), input: in})
	}
	keep := &formField{label: "Keep them", choices: []string{"keychain", "session"}, names: []string{"In the system keychain", "For this session only"},
		cycle: true, note: "Session details are forgotten on quit, and the CLI can't use them"}
	if f.session {
		keep.choice = 1
	}
	fields = append(fields, keep)
	about := "Your details go only to " + f.env.Name + " and are never written to project files."
	if len(f.names) == 0 {
		about = "This request sends no details; Reqscope keeps the token it gets back."
	}
	form := &formModal{title: "Sign in to " + f.env.Name, label: "sign in", fields: fields,
		note: []string{f.cfg.Method + " " + f.cfg.Path, about}}
	form.submit = func(m *Model, form *formModal) (tea.Cmd, error) {
		for i, name := range f.names {
			f.values[name] = fields[i].value()
		}
		f.session = keep.value() == "session"
		return m.trySignIn(f, form), nil
	}
	return form
}

// trySignIn sends the details, then shows what came back.
func (m *Model) trySignIn(f *signInFlow, form *formModal) tea.Cmd {
	root, creds, envID, cfg, details, session := m.root, m.credentials, f.env.ID, f.cfg, f.details(), f.session
	return m.waitFor("Signing in to "+f.env.Name+"…", func() applyMsg {
		attempt, err := creds.TrySignIn(context.Background(), root, envID, cfg, details, session)
		return func(m *Model) tea.Cmd {
			if err != nil {
				form.err = sentence(m.credentials.Sanitize(err.Error()))
				m.modal = form
				return nil
			}
			f.attempt = attempt
			if f.keep != nil {
				f.choice = *f.keep
				if f.choice.Refresh != nil {
					f.refreshName = strings.ToUpper(f.choice.Refresh.Method) + " " + f.choice.Refresh.Path
				}
			} else {
				f.choice = project.SignIn{AccessToken: attempt.AccessToken, RefreshToken: attempt.RefreshToken, ExpiresIn: attempt.ExpiresIn, Renew: allRenewals}
				f.choice.Header, f.choice.Scheme = m.contractAuthHeader(f.cfg.Module)
				if f.choice.RefreshToken != "" {
					f.choice.Refresh, f.refreshName = m.suggestRefresh(f)
				}
			}
			if f.choice.AccessToken == "" {
				m.pickTokenField(f, "access")
				return nil
			}
			m.confirmSignIn(f)
			return nil
		}
	})
}

// contractAuthHeader is where the contract says the token goes when it
// names a single API key header; the Authorization bearer header otherwise.
func (m *Model) contractAuthHeader(module string) (header, scheme string) {
	seen := map[string]bool{}
	for _, ep := range m.data.endpoints {
		if ep.ModuleID != module {
			continue
		}
		for _, raw := range object(ep.Context["securitySchemes"]) {
			s := object(raw)
			if s["type"] == "apiKey" && s["in"] == "header" {
				if name, _ := s["name"].(string); name != "" {
					seen[name] = true
				}
			} else if s != nil {
				return "", ""
			}
		}
	}
	if len(seen) == 1 {
		for name := range seen {
			return name, "none"
		}
	}
	return "", ""
}

// suggestRefresh finds the request that refreshes the token: one with
// refresh in its path, or an OAuth token request asked again.
func (m *Model) suggestRefresh(f *signInFlow) (*project.SignInRefresh, string) {
	likely := m.refreshEndpoints(f.cfg.Module)
	if len(likely) > 0 {
		r := refreshFor(*likely[0], f)
		return r, r.Method + " " + r.Path
	}
	if f.cfg.ContentType == formMedia && f.values["grant_type"] != "" {
		r := &project.SignInRefresh{Method: f.cfg.Method, Path: f.cfg.Path, ContentType: formMedia, Field: "refresh_token", Fields: map[string]string{"grant_type": "refresh_token"}}
		if id := f.values["client_id"]; id != "" {
			r.Fields["client_id"] = id
		}
		return r, r.Method + " " + r.Path
	}
	return nil, ""
}

// refreshEndpoints are the module's requests with refresh in their path.
func (m *Model) refreshEndpoints(module string) []*project.Endpoint {
	var out []*project.Endpoint
	for _, ep := range m.data.endpoints {
		if ep.ModuleID == module && strings.Contains(strings.ToLower(ep.Path), "refresh") && slices.Contains([]string{"GET", "POST", "PUT", "PATCH"}, ep.Method) {
			out = append(out, ep)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Method == "POST") != (out[j].Method == "POST") {
			return out[i].Method == "POST"
		}
		return out[i].Path < out[j].Path
	})
	return out
}

// refreshFor sends the refresh token the way ep's contract takes it: in a
// body field that names it, or as a bearer header when ep takes no body.
func refreshFor(ep project.Endpoint, f *signInFlow) *project.SignInRefresh {
	r := &project.SignInRefresh{Method: ep.Method, Path: ep.Path}
	if ep.Method == "GET" {
		return r
	}
	contentType, names, _, _ := signInDetails(ep)
	r.ContentType = contentType
	if len(names) == 0 && object(ep.Operation["requestBody"]) == nil {
		return r
	}
	for _, name := range names {
		if n := strings.ToLower(strings.NewReplacer("_", "", "-", "").Replace(name)); strings.Contains(n, "refresh") || n == "token" {
			r.Field = name
			return r
		}
	}
	// Name it as the sign-in response did: refreshToken or refresh_token.
	parts := strings.Split(f.choice.RefreshToken, "/")
	r.Field = strings.NewReplacer("~1", "/", "~0", "~").Replace(parts[len(parts)-1])
	if r.Field == "" {
		r.Field = "refreshToken"
	}
	return r
}

// confirmSignIn shows what the sign-in found, kept once the person
// chooses Done.
func (m *Model) confirmSignIn(f *signInFlow) {
	a := f.attempt
	name := func(pointer string) string {
		for _, field := range a.Fields {
			if field.Pointer == pointer {
				return field.Name
			}
		}
		return strings.ReplaceAll(strings.TrimPrefix(pointer, "/"), "/", ".")
	}
	access := name(f.choice.AccessToken)
	if a.ExpiresAt != nil && f.choice.AccessToken == a.AccessToken {
		access += quiet.Render(" · expires in " + roughDuration(a.ExpiresAt.Sub(m.clock())))
	}
	accepted := "✓ " + f.env.Name + " accepted your details"
	if len(f.details()) == 0 {
		accepted = "✓ " + f.env.Name + " signed you in"
	}
	lines := []string{okStyle.Render(accepted), "",
		quiet.Render("Access token   ") + access}
	if f.choice.RefreshToken != "" {
		lines = append(lines, quiet.Render("Refresh token  ")+name(f.choice.RefreshToken))
	}
	where := f.env.Name
	if url := strings.TrimSpace(f.env.BaseURLs[f.cfg.Module]); url != "" && !strings.Contains(url, "{{") {
		where = url
	}
	lines = append(lines, "", "Every request to "+where+" will send your access token.")
	switch {
	case f.choice.Refresh != nil:
		lines = append(lines, quiet.Render("Refreshed with "+f.refreshName+" when it expires."))
	default:
		lines = append(lines, quiet.Render("When it expires, you're signed in again."))
	}
	options := []choiceOption{{label: "Done", run: func(m *Model) tea.Cmd { m.finishSignIn(f); return nil }}}
	if f.choice.RefreshToken != "" {
		options = append(options, choiceOption{label: "Refresh another way…", run: func(m *Model) tea.Cmd { m.pickRefreshRequest(f); return nil }})
	}
	options = append(options, choiceOption{label: "Pick the token fields myself…", run: func(m *Model) tea.Cmd { m.pickTokenField(f, "access"); return nil }})
	m.modal = (&choiceModal{title: "Sign in to " + f.env.Name, lines: lines, options: options,
		below: []string{quiet.Render("Nothing is kept until you choose Done.")}}).open()
}

// pickTokenField asks which response field holds a token, from the fields
// the response has, their values masked.
func (m *Model) pickTokenField(f *signInFlow, which string) {
	prompt := "Which field is your access token?"
	if which == "refresh" {
		prompt = "Which field is your refresh token?"
	}
	c := &choiceModal{title: "Sign in to " + f.env.Name, lines: []string{prompt}}
	if which == "refresh" {
		c.options = append(c.options, choiceOption{label: "There isn't one", description: "Reqscope signs you in again when the token expires",
			run: func(m *Model) tea.Cmd {
				f.choice.RefreshToken, f.choice.Refresh = "", nil
				m.confirmSignIn(f)
				return nil
			}})
	}
	for _, field := range f.attempt.Fields {
		if field.Kind != "text" || which == "refresh" && field.Pointer == f.choice.AccessToken {
			continue
		}
		c.options = append(c.options, choiceOption{label: field.Name, meta: field.Preview, run: func(m *Model) tea.Cmd {
			if which == "access" {
				f.choice.AccessToken = field.Pointer
				m.pickTokenField(f, "refresh")
				return nil
			}
			f.choice.RefreshToken = field.Pointer
			if f.choice.Refresh == nil {
				f.choice.Refresh, f.refreshName = m.suggestRefresh(f)
			}
			m.confirmSignIn(f)
			return nil
		}})
	}
	if len(c.options) == 0 || which == "refresh" && len(c.options) == 1 {
		c.lines = append(c.lines, warnStyle.Render("▲ The response has no text field to use as a token."))
	}
	if which == "access" && len(c.options) == 0 {
		c.options = append(c.options, choiceOption{label: "Back to the details", run: func(m *Model) tea.Cmd { m.modal = m.signInForm(f); return nil }})
	}
	m.modal = c.open()
}

// pickRefreshRequest asks how to renew the sign-in when the token expires.
func (m *Model) pickRefreshRequest(f *signInFlow) {
	c := &choiceModal{title: "Sign in to " + f.env.Name, lines: []string{"How should Reqscope renew your sign-in?"}}
	for _, ep := range m.refreshEndpoints(f.cfg.Module) {
		summary, _ := ep.Operation["summary"].(string)
		c.options = append(c.options, choiceOption{label: "Refresh with " + ep.Method + " " + ep.Path, meta: summary, run: func(m *Model) tea.Cmd {
			f.choice.Refresh, f.refreshName = refreshFor(*ep, f), ep.Method+" "+ep.Path
			m.confirmSignIn(f)
			return nil
		}})
	}
	c.options = append(c.options, choiceOption{label: "Sign in again with my details", run: func(m *Model) tea.Cmd {
		f.choice.Refresh, f.refreshName = nil, ""
		m.confirmSignIn(f)
		return nil
	}})
	m.modal = c.open()
}

// finishSignIn keeps the sign-in.
func (m *Model) finishSignIn(f *signInFlow) {
	before, setUp := m.envAuth(f.env, f.cfg.Module), m.signInStatus(f.env.ID).SetUp
	if err := m.credentials.FinishSignIn(m.root, f.attempt, f.choice); err != nil {
		m.fail(err)
		return
	}
	m.forgetAuth()
	m.sync()
	m.ok("Signed in to " + f.env.Name + ". Requests now send your access token.")
	if !setUp {
		m.settleDefault(f.env, f.cfg.Module, project.AuthSignIn, before, "")
	}
}

// renewText says how the sign-in stays alive, in one line.
func renewText(cfg project.SignIn) string {
	var parts []string
	if cfg.Renew.BeforeExpiry && cfg.Refresh != nil {
		parts = append(parts, "refreshes before it expires")
	}
	if cfg.Renew.On401 {
		parts = append(parts, "renews after a 401 and sends again")
	}
	if cfg.Renew.SignInAgain {
		parts = append(parts, "signs in again when it must")
	}
	if len(parts) == 0 {
		return "Renewal is off: sign in again yourself when the token expires."
	}
	text := strings.Join(parts, ", ")
	return "Reqscope " + text + "."
}

// signInMenu is what can be done with a sign-in that is set up.
func (m *Model) signInMenu(e project.Resource, s project.SignInStatus) modal {
	cfg := *e.SignIn
	kept := "kept in the system keychain"
	if s.SessionOnly {
		kept = "kept for this session only"
	}
	state := okStyle.Render("✓ " + sentence(m.signInText(s)))
	switch {
	case s.Moved:
		url, _ := m.baseURL(e)
		state = warnStyle.Render("▲ " + e.Name + " now points to " + url + ". Sign in again to send your details there.")
	case !s.SignedIn:
		state = bold.Render("Signed out")
	}
	lines := []string{state, quiet.Render(cfg.Method + " " + cfg.Path + " · " + kept), quiet.Render(renewText(cfg))}
	var options []choiceOption
	if s.Details {
		label := "Sign in again"
		if !s.SignedIn {
			label = "Sign in"
		}
		options = append(options, choiceOption{label: label, run: func(m *Model) tea.Cmd {
			if s.Moved {
				m.confirmMovedSignIn(e)
				return nil
			}
			return m.signInAgain(e)
		}})
	}
	if s.SignedIn {
		options = append(options, choiceOption{label: "Sign out", description: "your details stay, so signing in again needs no typing", run: func(m *Model) tea.Cmd {
			if err := m.credentials.SignOut(m.root, e.ID); err != nil {
				m.fail(err)
				return nil
			}
			m.forgetAuth()
			m.ok("Signed out of " + e.Name)
			return nil
		}})
	}
	options = append(options,
		choiceOption{label: "Change details…", run: func(m *Model) tea.Cmd { m.changeSignInDetails(e); return nil }},
		choiceOption{label: "Renewal rules…", run: func(m *Model) tea.Cmd { m.renewalRules(e); return nil }},
		choiceOption{label: "Use another request…", run: func(m *Model) tea.Cmd { m.pickSignInRequest(e); return nil }},
		choiceOption{label: "Remove sign-in…", run: func(m *Model) tea.Cmd { m.confirmRemoveSignIn(e); return nil }},
	)
	return (&choiceModal{title: "Sign-in · " + e.Name, lines: lines, options: options, escLabel: "close"}).open()
}

// confirmMovedSignIn asks before sending details to an address the sign-in
// wasn't made for, with Cancel selected.
func (m *Model) confirmMovedSignIn(e project.Resource) {
	url, _ := m.baseURL(e)
	m.modal = (&choiceModal{title: "Sign in at a new address?", lines: []string{
		e.Name + " now points to " + url + ".", "Your sign-in details will be sent there."},
		options: []choiceOption{{label: "Cancel"}, {label: "Sign in at " + url, run: func(m *Model) tea.Cmd { return m.signInAgain(e) }}}}).open()
}

// signInAgain signs in with the kept details.
func (m *Model) signInAgain(e project.Resource) tea.Cmd {
	root, creds := m.root, m.credentials
	return m.waitFor("Signing in to "+e.Name+"…", func() applyMsg {
		_, err := creds.SignInAgain(context.Background(), root, e.ID, true)
		return func(m *Model) tea.Cmd {
			m.forgetAuth()
			if err != nil {
				m.fail(err)
				return nil
			}
			m.ok("Signed in to " + e.Name)
			return nil
		}
	})
}

// changeSignInDetails asks for the details again, keeping how the sign-in
// works.
func (m *Model) changeSignInDetails(e project.Resource) {
	keep := *e.SignIn
	f := &signInFlow{env: e, values: map[string]string{}, keep: &keep, session: m.signInStatus(e.ID).SessionOnly,
		cfg: project.SignIn{Module: keep.Module, Method: keep.Method, Path: keep.Path, ContentType: keep.ContentType}}
	found := false
	for _, ep := range m.data.endpoints {
		if ep.ModuleID == keep.Module && ep.Method == keep.Method && ep.Path == keep.Path {
			_, f.names, f.kinds, f.samples = signInDetails(*ep)
			found = true
		}
	}
	if !found {
		f.names = []string{"username", "password"}
	}
	m.modal = m.signInForm(f)
}

// renewalRules switches each renewal rule on or off.
func (m *Model) renewalRules(e project.Resource) {
	cfg := *e.SignIn
	onOff := func(label string, on bool, note string) *formField {
		f := &formField{label: label, choices: []string{"on", "off"}, names: []string{"On", "Off"}, note: note}
		if !on {
			f.choice = 1
		}
		return f
	}
	before := onOff("Refresh before it expires", cfg.Renew.BeforeExpiry, "when the token expires within 30 seconds")
	after := onOff("After a 401", cfg.Renew.On401, "renew the sign-in and send the request again, once")
	again := onOff("If refreshing fails", cfg.Renew.SignInAgain, "sign in again with your details")
	form := &formModal{title: "Renewal rules · " + e.Name, label: "save", fields: []*formField{before, after, again},
		note: []string{"How Reqscope keeps your sign-in to " + e.Name + " alive."}}
	form.cancel = func(m *Model) tea.Cmd { m.openSignIn(e.ID); return nil }
	form.submit = func(m *Model, f *formModal) (tea.Cmd, error) {
		cfg.Renew = project.SignInRenew{BeforeExpiry: before.value() == "on", On401: after.value() == "on", SignInAgain: again.value() == "on"}
		next := e.Environment
		next.SignIn = &cfg
		if err := project.SaveEnvironment(m.root, next, e.Revision, false, false); err != nil {
			return nil, err
		}
		m.forgetAuth()
		m.sync()
		m.ok("Saved renewal rules for " + e.Name)
		return nil, nil
	}
	m.modal = form
}

// confirmRemoveSignIn is a Choice list with Keep selected.
func (m *Model) confirmRemoveSignIn(e project.Resource) {
	m.modal = (&choiceModal{title: "Remove sign-in for " + e.Name + "?",
		lines: []string{"Requests stop sending your access token.", "Your details and tokens are forgotten."},
		options: []choiceOption{
			{label: "Keep sign-in"},
			{label: "Remove sign-in", consequence: "forgets your details", destructive: true, run: func(m *Model) tea.Cmd {
				if err := m.credentials.RemoveSignIn(m.root, e.ID); err != nil {
					m.fail(err)
					return nil
				}
				m.forgetAuth()
				m.sync()
				m.ok("Removed sign-in for " + e.Name)
				return nil
			}},
		}}).open()
}

// signInLine says what the sign-in did for a response, or how to sign in
// after a 401; empty when there is nothing to say.
func (m *Model) signInLine(ex *project.Exchange) string {
	if n := ex.SignIn; n != nil {
		switch {
		case n.Problem != "":
			return warnStyle.Render("▲ " + n.Problem + " Choose Sign in… from " + m.keyName(actPalette) + ".")
		case n.Renewed == "refreshed":
			return quiet.Render("↻ Your sign-in was refreshed first")
		case n.Renewed == "signed-in":
			return quiet.Render("↻ You were signed in again first")
		}
		return ""
	}
	if ex.Status == 401 && !m.signInStatus(m.data.activeEnv).SetUp && m.data.activeEnv != "" {
		return warnStyle.Render("▲ Not authorized. Set up sign-in so every request sends a token: choose Sign in… from " + m.keyName(actPalette) + ".")
	}
	return ""
}

// needsSignIn says whether the last response asks the person to sign in.
func (m *Model) needsSignIn(d *draft) bool {
	return d != nil && d.exchange != nil && d.exchange.Status == 401 && (d.exchange.SignIn == nil || d.exchange.SignIn.Problem != "")
}

// sendsSignIn says whether the request will carry the environment's access
// token: it goes to the API the sign-in is for, and doesn't set the header.
func (m *Model) sendsSignIn(d *draft) bool {
	e, ok := m.envByID(m.data.activeEnv)
	if !ok || e.SignIn == nil || m.requestAuth(d).auth.Use != project.AuthSignIn {
		return false
	}
	if m.draftModule(d) != e.SignIn.Module || headerSet(d.request.Headers, e.SignIn.HeaderName()) {
		return false
	}
	return m.signInStatus(e.ID).SignedIn
}

func headerSet(fields []project.RequestField, name string) bool {
	return slices.ContainsFunc(fields, func(f project.RequestField) bool { return strings.EqualFold(f.Name, name) && f.Value != "" })
}
