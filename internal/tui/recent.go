package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// recentProject is a project this user opened, remembered outside every
// project so it is never committed.
type recentProject struct {
	Path   string    `json:"path"`
	Name   string    `json:"name"`
	Opened time.Time `json:"opened"`
}

// recentLimit is how many recent projects are remembered.
const recentLimit = 8

// recentPath is the per-user file recent projects are kept in.
func recentPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "reqscope", "recent.json"), nil
}

// loadRecent lists recent projects, newest first, leaving out those whose
// folder is gone. A missing or unreadable list is an empty one.
func loadRecent() []recentProject {
	path, err := recentPath()
	if err != nil {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var all []recentProject
	if json.Unmarshal(b, &all) != nil {
		return nil
	}
	var out []recentProject
	for _, r := range all {
		if info, err := os.Stat(r.Path); err == nil && info.IsDir() {
			out = append(out, r)
		}
	}
	return out
}

// rememberRecent puts a project at the top of the list. Failing to remember
// costs only the shortcut, so errors are dropped.
func rememberRecent(path, name string, now time.Time) {
	file, err := recentPath()
	if err != nil {
		return
	}
	var all []recentProject
	if b, err := os.ReadFile(file); err == nil {
		json.Unmarshal(b, &all)
	} else if !errors.Is(err, os.ErrNotExist) {
		return
	}
	list := []recentProject{{Path: path, Name: name, Opened: now}}
	for _, r := range all {
		if r.Path != path && len(list) < recentLimit {
			list = append(list, r)
		}
	}
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return
	}
	if os.MkdirAll(filepath.Dir(file), 0700) != nil {
		return
	}
	tmp := file + ".tmp"
	if os.WriteFile(tmp, b, 0600) == nil {
		os.Rename(tmp, file)
	}
}

// homePath shortens a path under the home folder to ~.
func homePath(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(path, home+string(filepath.Separator)); ok {
		return "~" + string(filepath.Separator) + rest
	}
	return path
}

// runTime is when a run started as History shows it: minutes or hours ago
// on the same day, then yesterday with the time of day, days ago within a
// week, and the date after that.
func runTime(t, now time.Time) string {
	t = t.In(now.Location())
	y1, m1, d1 := t.Date()
	y2, m2, d2 := now.Date()
	// Calendar days are counted in UTC so a daylight-saving change, which
	// makes a local day 23 or 25 hours long, cannot shift the count.
	day := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }
	switch days := int(day(y2, m2, d2).Sub(day(y1, m1, d1)).Hours() / 24); {
	case days <= 0:
		return ago(t, now)
	case days == 1:
		return "yesterday " + t.Format("15:04")
	case days < 7:
		return fmt.Sprintf("%d days ago", days)
	case y1 == y2:
		return t.Format("2 Jan 15:04")
	}
	return t.Format("2 Jan 2006")
}

// ago says how long ago t was, as a person would.
func ago(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	case d < 48*time.Hour:
		return "yesterday"
	case d < 14*24*time.Hour:
		return fmt.Sprintf("%d days ago", int(d.Hours()/24))
	}
	return t.Format("2 Jan 2006")
}
