package project_test

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nikhil-sharma-b/reqscope/internal/project"
	"go.yaml.in/yaml/v3"
)

// TestWindowHolder is a second Reqscope window: it holds the project open
// until it is killed.
func TestWindowHolder(t *testing.T) {
	root := os.Getenv("REQSCOPE_TEST_WINDOW_ROOT")
	if root == "" {
		return
	}
	if _, err := project.OpenWindow(root); err != nil {
		t.Fatal(err)
	}
	os.Stdout.WriteString("holding\n")
	time.Sleep(time.Minute)
}

func TestWindowHeldByAnotherProcessIsReportedAndClearedWhenItDies(t *testing.T) {
	root := t.TempDir()
	if _, err := project.Init(root, "Demo", false); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestWindowHolder$")
	cmd.Env = append(os.Environ(), "REQSCOPE_TEST_WINDOW_ROOT="+root)
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	line, _ := bufio.NewReader(out).ReadString('\n')
	if !strings.Contains(line, "holding") {
		t.Fatalf("holder did not start: %q", line)
	}
	_, err := project.OpenWindow(root)
	var held *project.WindowHeld
	if !errors.As(err, &held) || held.PID != cmd.Process.Pid || held.Since.IsZero() {
		t.Fatalf("want the window held by %d, got %v", cmd.Process.Pid, err)
	}
	cmd.Process.Kill()
	cmd.Wait()
	w, err := project.OpenWindow(root)
	if err != nil {
		t.Fatalf("a dead window's lock was not cleared: %v", err)
	}
	w.Close()
}

func TestOneProcessMayOpenAProjectTwice(t *testing.T) {
	root := t.TempDir()
	project.Init(root, "Demo", false)
	a, err := project.OpenWindow(root)
	if err != nil {
		t.Fatal(err)
	}
	b, err := project.OpenWindow(root)
	if err != nil {
		t.Fatal(err)
	}
	a.Close()
	b.Close()
}

func TestInitKeepsLocalStateOutOfGit(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, ".gitignore"), []byte("node_modules"), 0644)
	if _, err := project.Init(root, "Demo", false); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(root, ".gitignore"))
	if string(b) != "node_modules\n.reqscope/\n" {
		t.Fatalf(".gitignore: %q", b)
	}
}

// unfinishedSave leaves a journal as a window that closed mid-save would.
func unfinishedSave(t *testing.T, root string, s project.Snapshot, name string) []byte {
	t.Helper()
	m := s.Manifest
	m.Name = name
	b, _ := yaml.Marshal(m)
	tx, _ := json.Marshal(map[string]any{"version": 1, "changes": []project.Change{{Path: "reqscope.yaml", ExpectedRevision: s.Revision, Content: b}}})
	if err := os.WriteFile(filepath.Join(root, ".reqscope-transaction.json"), tx, 0644); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRecoverFinishesAnUnfinishedSave(t *testing.T) {
	root := t.TempDir()
	s, _ := project.Init(root, "Before", false)
	unfinishedSave(t, root, s, "After")
	n, err := project.Recover(root)
	if err != nil || n != 1 {
		t.Fatalf("restored %d: %v", n, err)
	}
	if again, _ := project.Load(root); again.Manifest.Name != "After" {
		t.Fatalf("name %q", again.Manifest.Name)
	}
	if n, err := project.Recover(root); n != 0 || err != nil {
		t.Fatalf("nothing to restore: %d %v", n, err)
	}
}

func TestUnfinishedSaveThatConflictsIsKeptUntilDiscarded(t *testing.T) {
	root := t.TempDir()
	s, _ := project.Init(root, "Before", false)
	pending := unfinishedSave(t, root, s, "Pending")
	path := filepath.Join(root, "reqscope.yaml")
	disk, _ := os.ReadFile(path)
	disk = append(disk, []byte("# edited by hand\n")...)
	os.WriteFile(path, disk, 0644)

	_, err := project.Recover(root)
	var conflict *project.SaveConflict
	if !errors.As(err, &conflict) || conflict.Path != "reqscope.yaml" || string(conflict.Pending) != string(pending) || string(conflict.OnDisk) != string(disk) {
		t.Fatalf("want a conflict on reqscope.yaml, got %v", err)
	}
	var e *project.Error
	if !errors.As(err, &e) || e.Code != "revision_conflict" {
		t.Fatalf("the CLI still sees revision_conflict: %v", err)
	}
	if err := project.DiscardUnfinishedSave(root); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != string(disk) {
		t.Fatal("the file on disk was not kept")
	}
	if _, err := project.Load(root); err != nil {
		t.Fatal(err)
	}
}

func TestManifestFormatNamesTheVersionAndLine(t *testing.T) {
	root := t.TempDir()
	project.Init(root, "Demo", false)
	path := filepath.Join(root, "reqscope.yaml")
	b, _ := os.ReadFile(path)
	os.WriteFile(path, []byte(strings.Replace(string(b), "formatVersion: 1", "formatVersion: 3", 1)), 0644)
	var e *project.Error
	if _, err := project.Load(root); !errors.As(err, &e) || e.Code != "unsupported_format" {
		t.Fatalf("load: %v", err)
	}
	version, line, err := project.ManifestFormat(root)
	if err != nil || version != 3 || line < 1 {
		t.Fatalf("version %d line %d: %v", version, line, err)
	}
}
