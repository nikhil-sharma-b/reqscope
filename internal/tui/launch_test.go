package tui_test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
	"github.com/nikhil-sharma-b/reqscope/internal/tui"
	"go.yaml.in/yaml/v3"
)

// launch starts Reqscope in dir at the reference size, as the command does.
func launch(t *testing.T, dir string) *tui.Model {
	t.Helper()
	m, err := tui.New(dir, tui.KeyConfig{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	return m
}

// folder makes an empty folder called name.
func folder(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// quits is true when cmd ends the program.
func quits(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

func TestWelcomeOffersImportCreateAndRecentProjectsStillOnDisk(t *testing.T) {
	kept, gone := folder(t, "billing-svc"), folder(t, "old-svc")
	project.Init(kept, "billing", false)
	project.Init(gone, "retired", false)
	launch(t, kept).Close()
	launch(t, gone).Close()
	os.RemoveAll(gone)

	m := launch(t, folder(t, "petstore"))
	wantScreen(t, m, "Reqscope", "There's no project in", "petstore yet", "› Import an API spec", "Create an empty project", "Recent", "billing", "just now", "enter choose", "q quit")
	rejectScreen(t, m, "retired", "1 Endpoints", "sends to")
	press(m, "esc")
	wantScreen(t, m, "› Import an API spec")
	press(m, "down", "down", "enter")
	wantScreen(t, m, "billing", "1 Endpoints")

	config, _ := os.UserConfigDir()
	if b, err := os.ReadFile(filepath.Join(config, "reqscope", "recent.json")); err != nil || !strings.Contains(string(b), kept) {
		t.Fatalf("recent projects are not kept per user: %s %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(kept, "recent.json")); err == nil {
		t.Fatal("recent projects were written into the project")
	}
	if !quits(send(launch(t, folder(t, "x")), "q")) {
		t.Fatal("q does not quit Welcome")
	}
}

func TestCreatingAProjectOpensEmptyEndpoints(t *testing.T) {
	dir := folder(t, "petstore")
	m := launch(t, dir)
	press(m, "down", "enter")
	wantScreen(t, m, "Create a project", "petstore", "Name", "Letters, digits, - and _", "reqscope.yaml", ".gitignore", "enter create project", "esc back")
	press(m, "esc")
	wantScreen(t, m, "There's no project in")
	press(m, "down", "enter", "enter")
	wantScreen(t, m, "petstore", "1 Endpoints", "no environment yet", "No endpoints yet", "› Import an API spec", "Nothing is sent anywhere until you", "choose an environment", "enter import a spec", "✓ Created petstore")
	if s, err := project.Load(dir); err != nil || s.Manifest.Name != "petstore" {
		t.Fatalf("%+v %v", s, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".gitignore")); !strings.Contains(string(b), ".reqscope/") {
		t.Fatalf(".gitignore: %q", b)
	}
	press(m, "enter")
	wantScreen(t, m, "Import")
}

func TestImportFromWelcomeCreatesTheProjectOnlyAfterPreview(t *testing.T) {
	dir := folder(t, "orders")
	m := launch(t, dir)
	press(m, "enter")
	wantScreen(t, m, "Import an API spec", "orders")
	spec := []byte(`{"openapi":"3.1.0","info":{"title":"Orders","version":"1"},"paths":{"/orders":{"get":{"responses":{"200":{"description":"OK"}}}}}}`)
	if err := os.WriteFile(filepath.Join(dir, "orders.json"), spec, 0600); err != nil {
		t.Fatal(err)
	}
	press(m, "tab")
	wantScreen(t, m, "Choose a file", "orders.json")
	press(m, "enter", "enter")
	wantScreen(t, m, "1 operation", "Import and set up the project")
	rejectScreen(t, m, "1 Endpoints")
	if _, err := os.Stat(filepath.Join(dir, "reqscope.yaml")); !os.IsNotExist(err) {
		t.Fatalf("manifest exists before accepting the preview: %v", err)
	}
	press(m, "enter")
	if specs, err := project.Specifications(dir); err != nil || len(specs) != 1 {
		t.Fatalf("expected a project with one spec, got %d: %v", len(specs), err)
	}
	wantScreen(t, m, "1 Endpoints", "/orders", "✓ Imported 1 operation")
}

func TestAnInvalidNameKeepsCreateDisabled(t *testing.T) {
	dir := folder(t, "petstore")
	m := launch(t, dir)
	press(m, "down", "enter")
	typeText(m, " api!")
	wantScreen(t, m, "petstore api!", "✕ use letters, digits, - or _")
	press(m, "enter")
	wantScreen(t, m, "Create a project")
	if _, err := os.Stat(filepath.Join(dir, "reqscope.yaml")); err == nil {
		t.Fatal("an invalid name created a project")
	}
	for range 13 {
		press(m, "backspace")
	}
	wantScreen(t, m, "✕ enter a name")
}

func TestAFolderThatCannotBeWrittenIsAProblem(t *testing.T) {
	dir := folder(t, "locked")
	os.Chmod(dir, 0555)
	t.Cleanup(func() { os.Chmod(dir, 0755) })
	m := launch(t, dir)
	press(m, "down", "enter", "enter")
	wantScreen(t, m, "✕", "Can't write to", "locked", "chmod u+w", "Nothing was written", "› Choose another folder", "Try again", "Details:", "mode 555")
	rejectScreen(t, m, "1 Endpoints")
	os.Chmod(dir, 0755)
	press(m, "down", "enter")
	wantScreen(t, m, "Created locked", "1 Endpoints")
}

// TestWindowHolderProcess is another Reqscope window with the project open.
func TestWindowHolderProcess(t *testing.T) {
	root := os.Getenv("REQSCOPE_TUI_WINDOW_ROOT")
	if root == "" {
		return
	}
	if _, err := project.OpenWindow(root); err != nil {
		t.Fatal(err)
	}
	os.Stdout.WriteString("holding\n")
	time.Sleep(time.Minute)
}

func TestAProjectOpenInAnotherWindowIsAProblemUntilThatWindowCloses(t *testing.T) {
	root := folder(t, "petstore-api")
	project.Init(root, "petstore-api", false)
	other := exec.Command(os.Args[0], "-test.run=^TestWindowHolderProcess$")
	other.Env = append(os.Environ(), "REQSCOPE_TUI_WINDOW_ROOT="+root)
	out, _ := other.StdoutPipe()
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	defer other.Process.Kill()
	if line, _ := bufio.NewReader(out).ReadString('\n'); !strings.Contains(line, "holding") {
		t.Fatalf("other window did not start: %q", line)
	}

	m := launch(t, root)
	wantScreen(t, m, "▲", "petstore-api is open in another window", "Close Reqscope there", "clears the lock itself", "› Try again", "Open a different folder", fmt.Sprintf("process %d", other.Process.Pid), ".reqscope/lock")
	press(m, "enter")
	wantScreen(t, m, "is open in another window")

	// The other window crashes: its lock goes with it.
	other.Process.Kill()
	other.Wait()
	press(m, "enter")
	wantScreen(t, m, "petstore-api", "1 Endpoints")
}

// unfinishedSave leaves a journal renaming the project, as a window that
// closed mid-save would.
func unfinishedSave(t *testing.T, root string, name string) {
	t.Helper()
	s, err := project.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	man := s.Manifest
	man.Name = name
	b, _ := yaml.Marshal(man)
	tx, _ := json.Marshal(map[string]any{"version": 1, "changes": []project.Change{{Path: "reqscope.yaml", ExpectedRevision: s.Revision, Content: b}}})
	os.WriteFile(filepath.Join(root, ".reqscope-transaction.json"), tx, 0644)
}

func TestAnUnfinishedSaveThatConflictsAsksWhatToKeep(t *testing.T) {
	root := folder(t, "petstore")
	project.Init(root, "petstore", false)
	unfinishedSave(t, root, "pending-name")
	path := filepath.Join(root, "reqscope.yaml")
	b, _ := os.ReadFile(path)
	edited := strings.Replace(string(b), "name: petstore", "name: edited-name", 1)
	os.WriteFile(path, []byte(edited), 0644)

	m := launch(t, root)
	wantScreen(t, m, "✕", "An unfinished save conflicts with a file", "was saving reqscope.yaml", "won't guess", "› Show the differences", "Keep the file on disk — discards the unfinished save", "Open a different folder")
	press(m, "enter")
	wantScreen(t, m, "- name: edited-name", "+ name: pending-name", "Hide the differences")
	if s := screen(m); strings.Index(s, "- name") > strings.Index(s, "+ name") {
		t.Fatal("the file on disk should come first")
	}
	press(m, "down", "enter")
	wantScreen(t, m, "edited-name", "1 Endpoints")
	if got, _ := os.ReadFile(path); string(got) != edited {
		t.Fatal("the file on disk was not kept")
	}
}

func TestARecoveredSaveOpensEndpointsWithAMessage(t *testing.T) {
	root := folder(t, "petstore")
	project.Init(root, "petstore", false)
	unfinishedSave(t, root, "recovered")
	m := launch(t, root)
	wantScreen(t, m, "recovered", "1 Endpoints", "✓ Restored 1 unsaved change from last session")
}

func TestANewerProjectFormatIsAProblem(t *testing.T) {
	root := folder(t, "future")
	project.Init(root, "future", false)
	path := filepath.Join(root, "reqscope.yaml")
	b, _ := os.ReadFile(path)
	newer := strings.Replace(string(b), "formatVersion: 1", "formatVersion: 3", 1)
	os.WriteFile(path, []byte(newer), 0644)

	m := launch(t, root)
	wantScreen(t, m, "▲", "reqscope.yaml needs a newer Reqscope", "format version 3", "this Reqscope reads", "Upgrade Reqscope", "› Open a different folder", "Quit", "says formatVersion: 3")
	press(m, "down")
	if !quits(send(m, "enter")) {
		t.Fatal("Quit did not quit")
	}
	if got, _ := os.ReadFile(path); string(got) != newer {
		t.Fatal("reqscope.yaml was changed")
	}
}

func TestOpeningADifferentFolderLeavesAProblem(t *testing.T) {
	root := folder(t, "future")
	project.Init(root, "future", false)
	path := filepath.Join(root, "reqscope.yaml")
	b, _ := os.ReadFile(path)
	os.WriteFile(path, []byte(strings.Replace(string(b), "formatVersion: 1", "formatVersion: 3", 1)), 0644)
	other := folder(t, "orders")
	project.Init(other, "orders", false)

	m := launch(t, root)
	press(m, "enter")
	wantScreen(t, m, "Open a folder", "Folder")
	press(m, "esc")
	wantScreen(t, m, "needs a newer Reqscope")
	press(m, "enter", "ctrl+u")
	typeText(m, other)
	press(m, "enter")
	wantScreen(t, m, "orders", "1 Endpoints")
}

func TestABrokenManifestShowsTheLineToFix(t *testing.T) {
	root := folder(t, "petstore")
	project.Init(root, "petstore", false)
	path := filepath.Join(root, "reqscope.yaml")
	good, _ := os.ReadFile(path)
	broken := string(good) + "extra:\n  - path:specs/petstore.yaml\n    tags: [pets]\n"
	os.WriteFile(path, []byte(broken), 0644)
	line := strings.Count(broken, "\n")

	m := launch(t, root)
	wantScreen(t, m, "✕", fmt.Sprintf("reqscope.yaml has a mistake on line %d", line), fmt.Sprintf("Line %d is probably missing a space after", line-1), "path:specs/petstore.yaml", "tags: [pets]", "^", "› Open reqscope.yaml in your editor", "Reload", "Open a different folder")
	os.WriteFile(path, good, 0644)
	press(m, "down", "enter")
	wantScreen(t, m, "petstore", "1 Endpoints")
}
