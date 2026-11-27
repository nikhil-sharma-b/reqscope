package tui

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// useTheme applies a theme for one test and restores the terminal palette.
func useTheme(t *testing.T, th Theme, d display) {
	t.Helper()
	applyTheme(th, d)
	t.Cleanup(func() { applyTheme(terminalTheme(), display{}) })
}

func themedScreen(t *testing.T) string {
	t.Helper()
	m := fixture(t, 6)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	return m.View().Content
}

var (
	sgr        = regexp.MustCompile("\x1b\\[([0-9;:]*)m")
	colourSGR  = regexp.MustCompile("(^|;)(3[0-9]|4[0-9]|9[0-7]|10[0-7])(;|$)")
	trueColour = regexp.MustCompile("[34]8[;:]2[;:]")
)

func sgrParams(s string) []string {
	var out []string
	for _, m := range sgr.FindAllStringSubmatch(s, -1) {
		out = append(out, m[1])
	}
	return out
}

func TestTerminalPaletteUsesANSISlots(t *testing.T) {
	useTheme(t, terminalTheme(), display{})
	out := themedScreen(t)
	if trueColour.MatchString(out) || strings.Contains(out, "38;5;") {
		t.Fatal("terminal palette must use the 16 ANSI slots only")
	}
	for _, p := range sgrParams(out) {
		if regexp.MustCompile("(^|;)4[0-79](;|$)").MatchString(p) {
			t.Fatalf("tinted surface fill %q: fills must be reverse video", p)
		}
	}
	if got := accent.Render("x"); !strings.Contains(got, "36") {
		t.Fatalf("accent is cyan (SGR 36), got %q", got)
	}
	if got := faint.Render("x"); !strings.Contains(got, "90") {
		t.Fatalf("faint is bright black (SGR 90), got %q", got)
	}
	if got := quiet.Render("x"); !strings.Contains(got, "2m") || colourSGR.MatchString(sgrParams(got)[0]) {
		t.Fatalf("muted is the default foreground dimmed, got %q", got)
	}
	badge := statusBadge(200, "200 OK")
	if !strings.Contains(badge, "✓ 200 OK") || !strings.Contains(badge, "7") || !strings.Contains(badge, "32") {
		t.Fatalf("2xx badge is a reversed green ✓, got %q", badge)
	}
	if b := statusBadge(500, "500"); !strings.Contains(b, "✕ 500") || !strings.Contains(b, "31") {
		t.Fatalf("5xx badge is a reversed red ✕, got %q", b)
	}
}

func TestSelectedRowIsReverseVideo(t *testing.T) {
	useTheme(t, terminalTheme(), display{})
	got := row([]span{plain("pets")}, 8, true)
	if !strings.Contains(got, "\x1b[7m") {
		t.Fatalf("selected row is reverse video, got %q", got)
	}
}

func TestHintsUseFaint(t *testing.T) {
	useTheme(t, terminalTheme(), display{})
	if got := hint("q", "quit"); !strings.Contains(got, faint.Render("quit")) {
		t.Fatalf("key legends are faint, got %q", got)
	}
}

func writeTheme(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "theme.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

const lime = "theme: cockpit\nbase: terminal\ntokens:\n  accent: \"#C9F24D\"\n  danger: 9 bold\n  selection: reverse\n"

func TestCustomThemeOverridesTokens(t *testing.T) {
	th, err := loadTheme(writeTheme(t, lime), display{ansi256: true})
	if err != nil {
		t.Fatal(err)
	}
	useTheme(t, th, display{ansi256: true})
	if got := accent.Render("x"); !strings.Contains(got, "38;5;") {
		t.Fatalf("a hex colour uses a 256 index when the terminal has 256 colours, got %q", got)
	}
	if got := badStyle.Render("x"); !strings.Contains(got, "91") || !regexp.MustCompile("\\[(1;|.*;1;|.*;1m)").MatchString(got) {
		t.Fatalf("danger is slot 9 and bold, got %q", got)
	}
	if got := okStyle.Render("x"); !strings.Contains(got, "32") {
		t.Fatalf("unset tokens keep their slot, got %q", got)
	}
	out := themedScreen(t)
	if trueColour.MatchString(out) {
		t.Fatal("truecolour is never assumed")
	}
}

func TestCustomColourFallsBackToSlotWithout256(t *testing.T) {
	th, err := loadTheme(writeTheme(t, lime), display{})
	if err != nil {
		t.Fatal(err)
	}
	useTheme(t, th, display{})
	if got := accent.Render("x"); !strings.Contains(got, "36") || strings.Contains(got, "38;5") {
		t.Fatalf("without 256 colours the slot is used, got %q", got)
	}
}

func TestThemeTerminalMeansDefaults(t *testing.T) {
	th, err := loadTheme(writeTheme(t, "theme: terminal\n"), display{ansi256: true})
	if err != nil {
		t.Fatal(err)
	}
	if th != terminalTheme() {
		t.Fatal("theme: terminal is the terminal palette")
	}
}

func TestBrokenThemeFileFallsBackWithWarning(t *testing.T) {
	for name, body := range map[string]string{
		"yaml":  "tokens: [",
		"token": "theme: x\ntokens:\n  glow: red\n",
		"value": "theme: x\ntokens:\n  accent: purple\n",
		"base":  "theme: x\nbase: solarized\n",
	} {
		t.Run(name, func(t *testing.T) {
			path := writeTheme(t, body)
			th, warning := resolveTheme(func(k string) string {
				if k == "REQSCOPE_THEME" {
					return path
				}
				return ""
			}, display{})
			if th != terminalTheme() {
				t.Fatal("a broken file falls back to the terminal palette")
			}
			if !strings.Contains(warning, path) {
				t.Fatalf("warning names the file, got %q", warning)
			}
		})
	}
}

func TestMissingThemeFileIsTerminal(t *testing.T) {
	dir := t.TempDir()
	th, warning := resolveTheme(func(k string) string {
		if k == "XDG_CONFIG_HOME" {
			return dir
		}
		return ""
	}, display{})
	if warning != "" || th != terminalTheme() {
		t.Fatalf("missing file is the terminal palette, got %q", warning)
	}
}

func TestNamedThemeIsFoundInConfigDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "reqscope", "themes"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "reqscope", "themes", "cockpit.yaml"), []byte(lime), 0o600); err != nil {
		t.Fatal(err)
	}
	th, warning := resolveTheme(func(k string) string {
		return map[string]string{"XDG_CONFIG_HOME": dir, "REQSCOPE_THEME": "cockpit"}[k]
	}, display{ansi256: true})
	if warning != "" || th == terminalTheme() {
		t.Fatalf("named theme loads, got %q", warning)
	}
}

func TestNoColorDropsColourKeepsAttributes(t *testing.T) {
	for _, env := range []map[string]string{{"NO_COLOR": "1"}, {"TERM": "dumb"}} {
		d := detectDisplay(func(k string) string { return env[k] }, nil)
		if !d.noColor {
			t.Fatalf("%v turns colour off", env)
		}
	}
	th, _ := loadTheme(writeTheme(t, lime), display{noColor: true, ansi256: true})
	useTheme(t, th, display{noColor: true, ansi256: true})
	out := themedScreen(t) + statusBadge(500, "500") + prod.Render("▲ prod")
	for _, p := range sgrParams(out) {
		if colourSGR.MatchString(p) || strings.Contains(p, "38") || strings.Contains(p, "48") {
			t.Fatalf("colour SGR %q under NO_COLOR", p)
		}
	}
	if !strings.Contains(statusBadge(500, "500"), "7") || !strings.Contains(statusBadge(500, "500"), "✕ 500") {
		t.Fatal("badges stay reversed and carry a glyph")
	}
	if !strings.Contains(quiet.Render("x"), "2") {
		t.Fatal("dim stays")
	}
}

func TestASCIIGlyphs(t *testing.T) {
	d := detectDisplay(func(k string) string { return map[string]string{"LANG": "C"}[k] }, nil)
	if !d.ascii {
		t.Fatal("a non-UTF-8 locale uses ASCII glyphs")
	}
	if !detectDisplay(func(k string) string { return map[string]string{"LANG": "en_US.UTF-8", "REQSCOPE_ASCII": "1"}[k] }, nil).ascii {
		t.Fatal("REQSCOPE_ASCII=1 uses ASCII glyphs")
	}
	useTheme(t, terminalTheme(), d)
	out := themedScreen(t)
	for _, line := range strings.Split(out, "\n") {
		for _, r := range ansi.Strip(line) {
			if r > 126 {
				t.Fatalf("non-ASCII %q in %q", r, ansi.Strip(line))
			}
		}
	}
	for g, a := range glyphs {
		if len(a) == 0 || g == "" {
			t.Fatalf("glyph %q lacks a fallback", g)
		}
	}
}

func TestCustomThemeSetsScreenGround(t *testing.T) {
	th, err := loadTheme(writeTheme(t, "theme: x\ntokens:\n  bg: 0\n  text: 15\n"), display{})
	if err != nil {
		t.Fatal(err)
	}
	useTheme(t, th, display{})
	v := fixture(t, 3).View()
	if v.BackgroundColor == nil || v.ForegroundColor == nil {
		t.Fatal("a theme's bg and text colour the screen ground")
	}
	useTheme(t, th, display{noColor: true})
	if v := fixture(t, 3).View(); v.BackgroundColor != nil {
		t.Fatal("NO_COLOR leaves the ground to the terminal")
	}
	useTheme(t, terminalTheme(), display{})
	if v := fixture(t, 3).View(); v.BackgroundColor != nil || v.ForegroundColor != nil {
		t.Fatal("the terminal palette never paints the ground")
	}
}

func TestBusySpinnerTurns(t *testing.T) {
	useTheme(t, terminalTheme(), display{})
	m := fixture(t, 3)
	m.busy = &busy{label: "Sending"}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	if !m.spinning.Load() {
		t.Fatal("a running job turns the spinner on")
	}
	first := ansi.Strip(m.View().Content)
	m.Update(spinnerMsg{})
	if second := ansi.Strip(m.View().Content); first == second || !strings.Contains(second, spinnerFrames[1]) {
		t.Fatal("each tick shows the next frame")
	}
	m.busy = nil
	if m.Update(spinnerMsg{}); m.spinning.Load() {
		t.Fatal("the spinner stops with the job")
	}
}
