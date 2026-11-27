package tui_test

import (
	"os"
	"testing"
)

// TestMain points the per-user config somewhere private, so recent projects
// the tests open never reach the real one.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "reqscope-tui-home-")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	os.Setenv("XDG_CONFIG_HOME", home+"/.config")
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
