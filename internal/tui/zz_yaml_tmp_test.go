package tui

import (
	"os"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestTmpYAML(t *testing.T) {
	root := os.Getenv("BENCH_ROOT")
	if root == "" {
		t.Skip()
	}
	m, err := New(root, KeyConfig{})
	if err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: 150, Height: 40})
	dump := func(label string) { t.Logf("=== %s\n%s", label, ansi.Strip(m.View().Content)) }
	keyPress(m, "v")
	dump("endpoint v")
	keyPress(m, "esc")
	keyPress(m, "s")
	dump("schemas")
	keyPress(m, "v")
	dump("schema v")
}
