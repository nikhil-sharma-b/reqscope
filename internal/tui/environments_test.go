package tui_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
	"github.com/nikhil-sharma-b/reqscope/internal/tui"
)

func manageEnvironments(t *testing.T, m *tui.Model) {
	t.Helper()
	press(m, "e")
	moveTo(t, m, "Manage environments…")
	press(m, "enter")
}

func TestManageEnvironmentsOpensFromPickerAndReturnsAt80Columns(t *testing.T) {
	root := workspace(t, "https://api.example.test", "staging", false)
	s, _ := project.Load(root)
	staging, _ := s.Resolve("staging")
	staging.Variables = map[string]string{"tenantId": "acme", "region": "eu-west-1", "apiVersion": "2024-06"}
	if err := project.SaveEnvironment(root, staging.Environment, staging.Revision, false, false); err != nil {
		t.Fatal(err)
	}
	vault := project.NewCredentials(&memoryStore{values: map[string]string{}})
	binding := project.CredentialBinding{Name: "token", Kind: "bearer", Module: "api",
		Destination: "https://api.example.test/", In: "header", Field: "Authorization"}
	if err := vault.Save(root, staging.ID, binding, "private-token-value", false); err != nil {
		t.Fatal(err)
	}
	m := newCredentialModel(t, root, vault)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	press(m, "n", "esc")
	before := screen(m)
	manageEnvironments(t, m)
	wantScreen(t, m, "Environments", "staging — in use", "production", "No base URL", "New environment…")
	press(m, "enter")
	wantScreen(t, m, "Variables fill {{name}} in paths, headers and bodies.", "https://api.example.test · not production",
		"Add variable", "Credentials (1)…", "Authorization header · api.example.test", "Base URL and classification…", "Delete environment…",
		"tenantId", "acme", "region", "eu-west-1", "apiVersion", "2024-06")
	rejectScreen(t, m, "╭─", "Request fields", "private-token-value")
	if lines := strings.Split(screen(m), "\n"); len(lines) != 24 || ansiWidth(lines[len(lines)-1]) != 80 {
		t.Fatalf("expected an 80×24 screen:\n%s", screen(m))
	}
	press(m, "esc", "esc")
	if after := screen(m); before != after {
		t.Fatalf("leaving the manager did not return to the request:\n%s", after)
	}
}

func TestManageEnvironmentsCreatesWithVariablesOnly(t *testing.T) {
	root := workspace(t, "https://staging.example.test", "staging", false)
	s, _ := project.Load(root)
	staging, _ := s.Resolve("staging")
	staging.Variables["region"] = "eu-west-1"
	origin, _ := project.Origin("https://other.example.test")
	staging.ApprovedOrigins = []string{origin}
	if err := project.SaveEnvironment(root, staging.Environment, staging.Revision, false, false); err != nil {
		t.Fatal(err)
	}
	m := newModel(t, root, 80, 24)
	manageEnvironments(t, m)
	press(m, "G", "enter")
	wantScreen(t, m, "New environment", "New environments are not production. Credentials are never copied.")
	typeText(m, "qa")
	press(m, "tab")
	typeText(m, "https://qa.example.test")
	press(m, "tab")
	for i := 0; i <= len(s.Environments) && !strings.Contains(screen(m), "staging (variables only)"); i++ {
		press(m, "right")
	}
	wantScreen(t, m, "staging (variables only)")
	press(m, "enter")
	wantScreen(t, m, "Created qa", "staging — in use")
	s, _ = project.Load(root)
	qa, err := s.Resolve("qa")
	if err != nil || qa.Classification != "nonproduction" || qa.BaseURLs["api"] != "https://qa.example.test" ||
		qa.Variables["region"] != "eu-west-1" || len(qa.ApprovedOrigins) != 0 {
		t.Fatalf("created environment: %+v, %v", qa, err)
	}
}

func TestManageEnvironmentsRenamesAndDeletesVariables(t *testing.T) {
	root := workspace(t, "https://staging.example.test", "staging", false)
	s, _ := project.Load(root)
	staging, _ := s.Resolve("staging")
	staging.Variables["region"], staging.Variables["tenantId"] = "eu-west-1", "acme"
	if err := project.SaveEnvironment(root, staging.Environment, staging.Revision, false, false); err != nil {
		t.Fatal(err)
	}
	m := newModel(t, root, 80, 24)
	manageEnvironments(t, m)
	press(m, "enter")
	moveTo(t, m, "tenantId")
	press(m, "enter", "ctrl+u")
	typeText(m, "region")
	press(m, "tab", "enter")
	wantScreen(t, m, "Rename variable in staging", "✕ Already used in staging", "acme", "Renaming does not update references to {{tenantId}}.")
	s, _ = project.Load(root)
	staging, _ = s.Resolve("staging")
	if staging.Variables["region"] != "eu-west-1" || staging.Variables["tenantId"] != "acme" {
		t.Fatalf("duplicate name changed variables: %+v", staging.Variables)
	}
	press(m, "ctrl+u")
	typeText(m, "tenant")
	press(m, "tab", "enter")
	wantScreen(t, m, "tenant", "acme")
	rejectScreen(t, m, "tenantId")
	press(m, "d")
	rejectScreen(t, m, "Keep tenant")
	press(m, ":")
	wantScreen(t, m, "Rename or change value…", "Delete…")
	press(m, "down", "enter")
	wantScreen(t, m, "Keep tenant", "will no longer get {{tenant}}")
	press(m, "enter", ":", "down", "enter", "down", "enter")
	s, _ = project.Load(root)
	staging, _ = s.Resolve("staging")
	if len(staging.Variables) != 1 || staging.Variables["region"] != "eu-west-1" {
		t.Fatalf("variables after deletion: %+v", staging.Variables)
	}
}

func TestManageEnvironmentsClassifiesProductionByChoice(t *testing.T) {
	root := workspace(t, "https://staging.example.test", "staging", false)
	m := newModel(t, root, 80, 24)
	manageEnvironments(t, m)
	press(m, "enter")
	moveTo(t, m, "Base URL and classification…")
	press(m, "enter")
	moveTo(t, m, "Production")
	press(m, "enter", "ctrl+s")
	wantScreen(t, m, "Mark staging as production?", "sends ask first", "--confirm")
	if !selected(m, "Keep as not production") {
		t.Fatal("Keep as not production is not selected")
	}
	press(m, "enter")
	s, _ := project.Load(root)
	staging, _ := s.Resolve("staging")
	if staging.Classification != "nonproduction" {
		t.Fatal("the safe option changed the classification")
	}
	press(m, "enter", "ctrl+s", "down", "enter")
	wantScreen(t, m, "▲ PRODUCTION", "Saved staging")
	s, _ = project.Load(root)
	staging, _ = s.Resolve("staging")
	if staging.Classification != "production" {
		t.Fatal("did not save production classification")
	}
}

func TestEnvironmentEditSelectAndAllowCLI(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	root := t.TempDir()
	project.Init(root, "Demo", false)
	m := newModel(t, root)
	manageEnvironments(t, m)
	moveTo(t, m, "staging")
	press(m, "enter")
	moveTo(t, m, "Base URL and classification…")
	press(m, "enter")
	wantScreen(t, m, "Edit staging", "Base URLs")
	moveTo(t, m, "+ add")
	press(m, "enter")
	typeText(m, "api=https://staging.example.com/v1")
	press(m, "enter", "ctrl+s")
	wantScreen(t, m, "Saved staging")
	press(m, "g", "enter")
	typeText(m, "ordinary")
	press(m, "tab")
	typeText(m, "value")
	press(m, "enter")
	s, _ := project.Load(root)
	e, _ := s.Resolve("staging")
	if e.BaseURLs["api"] != "https://staging.example.com/v1" || e.Variables["ordinary"] != "value" {
		t.Fatalf("%+v", e)
	}
	press(m, "e")
	moveTo(t, m, "staging")
	press(m, "enter")
	wantScreen(t, m, "Now sending to staging", "● staging")
	allowCLI := func() {
		t.Helper()
		press(m, "esc")
		moveTo(t, m, "Origins and CLI access…")
		press(m, "enter")
		moveTo(t, m, "CLI · staging")
		press(m, "enter")
	}
	allowCLI()
	wantScreen(t, m, "Allow the CLI to use staging?", "Exact origins", "https://staging.example.com")
	press(m, "esc")
	if _, err := project.CheckCLIAccess(root, "staging", "api", ""); err == nil {
		t.Fatal("cancelling granted access")
	}
	press(m, "esc", "enter")
	allowCLI()
	press(m, "down", "enter")
	if _, err := project.CheckCLIAccess(root, "staging", "api", ""); err != nil {
		t.Fatal(err)
	}
	reopened := newModel(t, root)
	wantScreen(t, reopened, "● staging")
}

func TestEnvironmentStaysVisibleAtNarrowWidths(t *testing.T) {
	root := workspace(t, "https://staging.example.com/v1", "staging", false)
	m := newModel(t, root)
	for _, width := range []int{120, 100, 80} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		header := strings.SplitN(screen(m), "\n", 2)[0]
		if !strings.Contains(header, "staging") {
			t.Fatalf("width %d header lacks the environment: %q", width, header)
		}
	}
}

func TestEnvironmentDeleteAsksFirst(t *testing.T) {
	root := workspace(t, "https://staging.example.test", "staging", false)
	m := newModel(t, root, 80, 24)
	manageEnvironments(t, m)
	moveTo(t, m, "staging")
	press(m, "d")
	rejectScreen(t, m, "Delete staging?")
	deleteStaging := func() {
		t.Helper()
		press(m, "enter")
		moveTo(t, m, "Delete environment…")
		press(m, "enter")
	}
	deleteStaging()
	wantScreen(t, m, "Delete staging?", "1 base URL and 0 variables", "CLI access is revoked", "Stored credentials stay on this machine",
		"It is in use. Choose an environment before sending again.")
	if !selected(m, "Keep staging") {
		t.Fatal("Keep staging is not selected")
	}
	press(m, "esc")
	if s, _ := project.Load(root); len(s.Environments) != 3 {
		t.Fatal("cancel deleted")
	}
	press(m, "enter")
	if s, _ := project.Load(root); len(s.Environments) != 3 {
		t.Fatal("enter selected deletion instead of keeping the environment")
	}
	press(m, "down", "enter")
	wantScreen(t, m, "Deleted staging", "no environment yet")
	s, _ := project.Load(root)
	if _, err := s.Resolve("staging"); err == nil {
		t.Fatal("not deleted")
	}
}

func TestLoweringProductionAsksFirst(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	root := t.TempDir()
	project.Init(root, "Lower", false)
	m := newModel(t, root)
	manageEnvironments(t, m)
	moveTo(t, m, "production")
	press(m, "enter")
	moveTo(t, m, "Base URL and classification…")
	press(m, "enter")
	wantScreen(t, m, "Production", "yes, ask before every send")
	moveTo(t, m, "Production")
	press(m, "enter", "ctrl+s")
	wantScreen(t, m, "Stop treating production as production?")
	press(m, "esc")
	wantScreen(t, m, "Edit production")
	if s, _ := project.Load(root); s.Environments[1].Classification != "production" {
		t.Fatal("cancel lowered the classification")
	}
	press(m, "ctrl+s", "down", "enter")
	s, _ := project.Load(root)
	e, _ := s.Resolve("production")
	if e.Classification != "nonproduction" {
		t.Fatalf("%+v", e)
	}
}

func TestImportedAPIsNeedABaseURL(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	root := t.TempDir()
	project.Init(root, "Pets", false)
	file := filepath.Join(t.TempDir(), "api.yaml")
	os.WriteFile(file, []byte("openapi: 3.0.3\ninfo: {title: Petstore, version: '1'}\npaths: {'/pets': {get: {responses: {'200': {description: OK}}}}}\n"), 0600)
	if _, err := project.ImportSpecification(root, file, false); err != nil {
		t.Fatal(err)
	}
	m := newModel(t, root)
	press(m, "e", "j", "enter", "enter")
	wantScreen(t, m, "No base URL for Petstore in staging")
	manageEnvironments(t, m)
	moveTo(t, m, "staging")
	wantScreen(t, m, "No base URL: requests can't be sent until you set one")
	press(m, "enter")
	moveTo(t, m, "Base URL and classification…")
	press(m, "enter")
	moveTo(t, m, "Petstore")
	press(m, "enter")
	typeText(m, "https://pets.example.com")
	press(m, "enter", "ctrl+s", "1", "enter")
	wantScreen(t, m, "https://pets.example.com/pets")
}

func TestMaskedCredentialsReplaceDeleteAndSessionFallback(t *testing.T) {
	for _, unavailable := range []bool{false, true} {
		t.Run(map[bool]string{false: "keychain", true: "session"}[unavailable], func(t *testing.T) {
			root := workspace(t, "https://api.example.test", "staging", false)
			store := &memoryStore{unavailable: unavailable, values: map[string]string{}}
			vault := project.NewCredentials(store)
			m := newCredentialModel(t, root, vault)
			add := func(value string, replace bool) {
				t.Helper()
				if replace {
					press(m, "enter")
					wantScreen(t, m, "Replace the value…", "Delete…")
					press(m, "enter")
				} else {
					moveTo(t, m, "Add credential…")
					press(m, "enter")
					typeText(m, "login")
				}
				wantScreen(t, m, "credential for staging")
				press(m, "tab", "tab", "ctrl+u")
				typeText(m, "api")
				press(m, "tab", "ctrl+u")
				typeText(m, "https://api.example.test/")
				press(m, "tab", "tab", "tab")
				typeText(m, value)
				wantScreen(t, m, "•••")
				rejectScreen(t, m, value)
				press(m, "tab", "enter")
				if replace {
					wantScreen(t, m, "Replace login?", "CLI access")
					if !selected(m, "Cancel, back to form") {
						t.Fatal("replacement is not safe by default")
					}
					press(m, "enter")
					if _, err := project.CheckCLIAccess(root, "staging", "api", ""); err != nil {
						t.Fatalf("cancelling replacement revoked CLI access: %v", err)
					}
					press(m, "enter", "down", "enter")
				}
				if unavailable && !replace {
					wantScreen(t, m, "Keychain unavailable", "Nothing was saved", "unlock the keychain and retry")
					if !selected(m, "Keep login for this session only") {
						t.Fatal("session-only fallback is not selected")
					}
					if states, _ := vault.Inspect(root, "staging"); len(states) != 0 && !replace {
						t.Fatal("an unavailable keychain silently fell back to memory")
					}
					press(m, "down", "enter")
					wantScreen(t, m, "New credential for staging", "•••")
					rejectScreen(t, m, value)
					press(m, "enter", "enter")
				}
			}
			manageEnvironments(t, m)
			moveTo(t, m, "staging")
			press(m, "enter")
			moveTo(t, m, "Credentials (0)…")
			press(m, "enter")
			wantScreen(t, m, "Credentials for staging", "No credentials yet")
			add("entry-private-value", false)
			if states, _ := vault.Inspect(root, "staging"); len(states) != 1 || !states[0].Configured {
				t.Fatalf("not saved: %+v", states)
			}
			wantScreen(t, m, "login", map[bool]string{false: "system keychain", true: "session only"}[unavailable])
			rejectScreen(t, m, "private-value")
			review, _ := project.ReviewAccess(root, "staging")
			project.ApproveAccess(root, review)
			add("replacement-private-value", true)
			if _, err := project.CheckCLIAccess(root, "staging", "api", ""); err == nil {
				t.Fatal("replacing a credential kept the CLI grant")
			}
			moveTo(t, m, "login")
			press(m, "d")
			rejectScreen(t, m, "Delete login?")
			press(m, "enter", "down", "enter")
			wantScreen(t, m, "Delete login?", "Keep credential")
			press(m, "down", "enter")
			if states, _ := vault.Inspect(root, "staging"); len(states) != 0 || len(store.values) != 0 {
				t.Fatal("not deleted")
			}
		})
	}
}

func TestCredentialCanBeKeptForThisSessionOnly(t *testing.T) {
	root := workspace(t, "https://api.example.test/v2", "staging", false)
	store := &memoryStore{values: map[string]string{}}
	vault := project.NewCredentials(store)
	m := newCredentialModel(t, root, vault)
	manageEnvironments(t, m)
	moveTo(t, m, "staging")
	press(m, "enter")
	moveTo(t, m, "Credentials (0)…")
	press(m, "enter", "enter")
	typeText(m, "token")
	press(m, "tab", "right", "tab", "tab")
	wantScreen(t, m, "https://api.example.test/v2", "Exact origin and path")
	press(m, "tab", "right", "tab", "ctrl+u")
	typeText(m, "api_key")
	press(m, "tab")
	typeText(m, "private-query-value")
	wantScreen(t, m, "•••")
	rejectScreen(t, m, "private-query-value")
	press(m, "tab", "right")
	wantScreen(t, m, "For this session only")
	press(m, "enter")
	wantScreen(t, m, "session only")
	states, err := vault.Inspect(root, "staging")
	want := project.CredentialBinding{Name: "token", Kind: "api-key", Module: "api", Destination: "https://api.example.test/v2", In: "query", Field: "api_key"}
	if err != nil || len(states) != 1 || !states[0].Configured || states[0].Binding != want {
		t.Fatalf("session credential: %+v, %v", states, err)
	}
	reopened, err := project.NewCredentials(store).Inspect(root, "staging")
	if err != nil || len(reopened) != 1 || reopened[0].Configured || len(store.values) != 0 {
		t.Fatalf("credential survived the session: %+v, %v", reopened, err)
	}
}

func TestManageOriginApprovalsAndCLIAccess(t *testing.T) {
	root := workspace(t, "https://api.example.test/v2", "staging", false)
	m := newModel(t, root, 80, 24)
	manageEnvironments(t, m)
	moveTo(t, m, "Origins and CLI access…")
	press(m, "enter", "enter", "tab")
	typeText(m, "https://extra.example.test")
	press(m, "enter")
	wantScreen(t, m, "Approve origin?", "Allows interactive requests in staging")
	if !selected(m, "Cancel") {
		t.Fatal("origin approval is not safe by default")
	}
	press(m, "down", "enter")
	d := project.RequestDraft{Module: "api", Method: "GET", URL: "https://extra.example.test/pets"}
	if _, err := project.PrepareRequest(root, "staging", d, true); err != nil {
		t.Fatal(err)
	}
	moveTo(t, m, "CLI · staging")
	press(m, "enter")
	wantScreen(t, m, "Allow the CLI to use staging?", "https://api.example.test/v2")
	press(m, "down", "enter")
	moveTo(t, m, "https://extra.example.test:443")
	press(m, "enter")
	wantScreen(t, m, "Revoke approval?", "Requests to this origin in staging will ask again")
	if !selected(m, "Keep approval") {
		t.Fatal("revocation was selected by default")
	}
	press(m, "enter")
	if _, err := project.PrepareRequest(root, "staging", d, true); err != nil {
		t.Fatalf("keeping the approval blocked the request: %v", err)
	}
	press(m, "enter", "down", "enter")
	if _, err := project.PrepareRequest(root, "staging", d, true); err == nil {
		t.Fatal("revoking the origin did not restore the request gate")
	}
	if _, err := project.CheckCLIAccess(root, "staging", "api", ""); err != nil {
		t.Fatalf("revoking an origin removed the separate CLI grant: %v", err)
	}
	moveTo(t, m, "CLI · staging")
	press(m, "enter", "down", "enter")
	if _, err := project.CheckCLIAccess(root, "staging", "api", ""); err == nil {
		t.Fatal("CLI grant survived revocation")
	}

	moveTo(t, m, "Approve an origin…")
	press(m, "enter", "left", "left", "tab") // staging → local → imports
	typeText(m, "https://specs.example.test")
	press(m, "enter")
	wantScreen(t, m, "Allows spec imports for this project on this machine.")
	press(m, "down", "enter")
	imports, _, err := project.InspectApprovals(root)
	if err != nil || len(imports) != 1 || imports[0] != "https://specs.example.test:443" {
		t.Fatalf("import approvals: %v, %v", imports, err)
	}
	moveTo(t, m, "https://specs.example.test:443")
	press(m, "enter")
	wantScreen(t, m, "Imports will need approval again")
	press(m, "down", "enter")
	imports, _, err = project.InspectApprovals(root)
	if err != nil || len(imports) != 0 {
		t.Fatalf("import approval survived revocation: %v, %v", imports, err)
	}
}

func TestUnreadableKeychainShowsOnlyIdentitiesUntilRecovered(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	root := t.TempDir()
	s, _ := project.Init(root, "private-value-from-unreadable-store", false)
	for _, name := range []string{"staging", "production"} {
		e, _ := s.Resolve(name)
		e.BaseURLs["api"] = "https://example.test"
		project.SaveEnvironment(root, e.Environment, e.Revision, false, false)
	}
	store := &memoryStore{values: map[string]string{}}
	b := project.CredentialBinding{Name: "login", Kind: "bearer", Module: "api", Destination: "https://example.test/private-value-from-unreadable-store", In: "header", Field: "Authorization"}
	if err := project.NewCredentials(store).Save(root, "production", b, "private-value-from-unreadable-store", false); err != nil {
		t.Fatal(err)
	}
	store.unavailable = true
	vault := project.NewCredentials(store)
	m := newCredentialModel(t, root, vault)
	production, _ := s.Resolve("production")
	wantScreen(t, m, "cannot read your stored credentials", production.ID)
	rejectScreen(t, m, "private-value-from-unreadable-store")
	moveTo(t, m, production.ID)
	press(m, "u")
	wantScreen(t, m, "Requests go to "+production.ID)
	press(m, "c", "enter", "enter")
	wantScreen(t, m, "Replace credential for")
	rejectScreen(t, m, "private-value-from-unreadable-store")
	press(m, "tab", "tab")
	typeText(m, "api")
	press(m, "tab")
	typeText(m, "https://example.test/")
	press(m, "tab", "tab", "tab")
	typeText(m, "session-replacement")
	press(m, "tab", "enter", "down", "enter", "enter")
	if states, err := vault.Inspect(root, "production"); err != nil || len(states) != 1 || !states[0].Configured {
		t.Fatalf("%+v %v", states, err)
	}
	press(m, "esc")
	wantScreen(t, m, "1 Endpoints")
}

func TestExternalChangesReloadCleanDraftsAndKeepEditedOnes(t *testing.T) {
	root := workspace(t, "https://api.example.test", "staging", false)
	c := saveCase(t, root, "Saved", project.RequestDraft{Module: "api", Method: "GET", URL: "/original", BodyType: "raw"})
	m := newModel(t, root)
	press(m, "enter")
	c.Request.URL = "/external"
	external, err := project.SaveCase(root, c.Case, c.Revision, false)
	if err != nil {
		t.Fatal(err)
	}
	poll(t, m)
	wantScreen(t, m, "/external")
	rejectScreen(t, m, "changed on disk")

	press(m, "enter", "ctrl+u")
	typeText(m, "/local-draft")
	press(m, "enter")
	external.Request.URL = "/external-two"
	external, err = project.SaveCase(root, external.Case, external.Revision, false)
	if err != nil {
		t.Fatal(err)
	}
	poll(t, m)
	wantScreen(t, m, "/local-draft", "changed on disk")
	press(m, "ctrl+s")
	wantScreen(t, m, "Changed on disk", "/external-two", "/local-draft", "Keep mine — replaces the version on disk", "Take the version on disk — your edits are lost")
	if !selected(m, "Keep editing") {
		t.Fatal("keep editing is not selected")
	}
	press(m, "o", "t", "enter")
	if current, _ := project.GetCase(root, c.ID); current.Request.URL != "/external-two" {
		t.Fatal("saving overwrote the version on disk before asking")
	}
	wantScreen(t, m, "/local-draft")
	press(m, "ctrl+s", "down", "enter")
	if current, _ := project.GetCase(root, c.ID); current.Request.URL != "/local-draft" {
		t.Fatal("keep mine did not save")
	}

	// Invalid outside edits never replace a usable draft.
	path := filepath.Join(root, "cases", c.ID+".yaml")
	os.WriteFile(path, []byte("invalid: ["), 0600)
	poll(t, m)
	wantScreen(t, m, "/local-draft")
	external.Request.URL = "/theirs"
	raw, _ := json.Marshal(external.Case)
	os.WriteFile(path, raw, 0600)
	press(m, "enter", "ctrl+u")
	typeText(m, "/mine")
	press(m, "enter")
	poll(t, m)
	press(m, "ctrl+s", "down", "down", "enter")
	wantScreen(t, m, "/theirs", "Loaded the version on disk")
	press(m, "enter", "ctrl+u")
	typeText(m, "/discard-me")
	press(m, "enter", ":")
	typeText(m, "discard edits")
	press(m, "enter")
	wantScreen(t, m, "/theirs")
	rejectScreen(t, m, "/discard-me")
}
