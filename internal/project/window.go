package project

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"
	"golang.org/x/sys/unix"
)

// LocalDir holds what belongs to this machine and never to the project's
// history: the window lock today. Init keeps it out of Git.
const LocalDir = ".reqscope"

// WindowLockPath is the window lock, relative to the project root.
var WindowLockPath = filepath.Join(LocalDir, "lock")

// Window keeps a project open in one Reqscope window. Another process cannot
// open the project while it is held; when the holder exits, crashed or not,
// the operating system lets go of the lock, so nothing is left to clear.
type Window struct {
	root   string
	closed bool
}

// WindowHeld says another running process has the project open.
type WindowHeld struct {
	Path  string
	PID   int
	Since time.Time
}

// Error names the process holding the project.
func (e *WindowHeld) Error() string {
	return fmt.Sprintf("project is open in another window (process %d)", e.PID)
}

// heldWindow is this process's hold on one project's lock, shared by every
// Window it opened there.
type heldWindow struct {
	f *os.File
	n int
}

// One process may open a project more than once (a window reopening it after
// a problem, tests); it shares the one lock.
var (
	windowsMu sync.Mutex
	windows   = map[string]*heldWindow{}
)

// OpenWindow takes the project's window lock. It fails with *WindowHeld
// while another process holds it, and with a permission error when the
// folder cannot be written.
func OpenWindow(root string) (*Window, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	windowsMu.Lock()
	defer windowsMu.Unlock()
	if h := windows[abs]; h != nil {
		h.n++
		return &Window{root: abs}, nil
	}
	if err := safePath(abs, WindowLockPath); err != nil {
		return nil, err
	}
	dir := filepath.Join(abs, LocalDir)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	// Projects made before Init ignored the directory still keep it out
	// of Git.
	ignore := filepath.Join(dir, ".gitignore")
	if _, err := os.Stat(ignore); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(ignore, []byte("*\n"), 0644); err != nil {
			return nil, err
		}
	}
	path := filepath.Join(abs, WindowLockPath)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0644)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, readHolder(path)
		}
		return nil, err
	}
	stamp := strconv.Itoa(os.Getpid()) + " " + time.Now().UTC().Format(time.RFC3339) + "\n"
	if err := f.Truncate(0); err == nil {
		f.WriteAt([]byte(stamp), 0)
	}
	windows[abs] = &heldWindow{f: f, n: 1}
	return &Window{root: abs}, nil
}

// readHolder reads who holds the lock, as far as the file says.
func readHolder(path string) *WindowHeld {
	held := &WindowHeld{Path: WindowLockPath}
	b, _ := os.ReadFile(path)
	fields := strings.Fields(string(b))
	if len(fields) >= 1 {
		held.PID, _ = strconv.Atoi(fields[0])
	}
	if len(fields) >= 2 {
		held.Since, _ = time.Parse(time.RFC3339, fields[1])
	}
	return held
}

// Close lets go of the project; closing twice does nothing.
func (w *Window) Close() {
	if w == nil {
		return
	}
	windowsMu.Lock()
	defer windowsMu.Unlock()
	if w.closed {
		return
	}
	w.closed = true
	h := windows[w.root]
	if h == nil {
		return
	}
	if h.n--; h.n == 0 {
		unix.Flock(int(h.f.Fd()), unix.LOCK_UN)
		h.f.Close()
		delete(windows, w.root)
	}
}

// SaveConflict is a save that was cut short, whose file has since changed
// outside Reqscope. Reqscope does not guess which to keep.
type SaveConflict struct {
	Path    string
	Pending []byte
	OnDisk  []byte
	// Started is when the unfinished save was written; Edited is when the
	// file last changed.
	Started, Edited time.Time
}

// Error says which file conflicts, in the words the CLI has always used.
func (e *SaveConflict) Error() string {
	return fmt.Sprintf("%s changed during interrupted transaction; reconcile it with %s before retrying", e.Path, journalName)
}

// Unwrap keeps the conflict a revision_conflict for the CLI.
func (e *SaveConflict) Unwrap() error { return &Error{Code: "revision_conflict", Message: e.Error()} }

// Recover finishes a save that was cut short and says how many files it
// restored. A conflicting save is left alone and reported as *SaveConflict.
func Recover(root string) (int, error) {
	unlock, n, err := lock(root)
	if err != nil {
		return 0, err
	}
	unlock()
	return n, nil
}

// ManifestError is reqscope.yaml that cannot be parsed. Err says why and,
// when the parser knows, on which line.
type ManifestError struct{ Err error }

func (e *ManifestError) Error() string { return e.Err.Error() }

// Unwrap keeps the parse error's code for the CLI.
func (e *ManifestError) Unwrap() error { return e.Err }

// ReplaceManifest writes reqscope.yaml as given, under the project lock and
// atomically. It is how a person's own fix to a broken file is saved, so it
// does not validate.
func ReplaceManifest(root string, content []byte) error {
	return locked(root, func() error {
		if err := safePath(root, "reqscope.yaml"); err != nil {
			return err
		}
		return atomicWrite(filepath.Join(root, "reqscope.yaml"), content)
	})
}

// DiscardUnfinishedSave drops a save that was cut short, keeping every file
// as it is on disk.
func DiscardUnfinishedSave(root string) error {
	if err := safePath(root, journalName); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(root, journalName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return syncDir(root)
}

// ManifestFormat reads the format version reqscope.yaml declares and the
// line it is on, without validating the rest.
func ManifestFormat(root string) (version, line int, err error) {
	b, err := os.ReadFile(filepath.Join(root, "reqscope.yaml"))
	if err != nil {
		return 0, 0, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return 0, 0, err
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return 0, 0, Fail("invalid_input", "reqscope.yaml is not a mapping")
	}
	m := doc.Content[0]
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == "formatVersion" {
			v, err := strconv.Atoi(m.Content[i+1].Value)
			return v, m.Content[i].Line, err
		}
	}
	return 0, 0, Fail("invalid_input", "reqscope.yaml has no formatVersion")
}

// ignoreLocalDir adds the local directory to the project's .gitignore.
func ignoreLocalDir(root string) error {
	path := filepath.Join(root, ".gitignore")
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, line := range strings.Split(string(b), "\n") {
		if l := strings.TrimSpace(line); l == LocalDir+"/" || l == LocalDir || l == "/"+LocalDir+"/" {
			return nil
		}
	}
	text := string(b)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return atomicWrite(path, []byte(text+LocalDir+"/\n"))
}
