package tui

import (
	"errors"
	"fmt"
	"image/color"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"go.yaml.in/yaml/v3"
)

// detectDisplay reads what the terminal can show from its environment. out
// is the terminal, asked for its colour support; nil means 16 colours.
func detectDisplay(getenv func(string) string, out io.Writer) display {
	d := display{noColor: getenv("NO_COLOR") != "" || getenv("TERM") == "dumb"}
	if out != nil {
		var env []string
		for _, k := range []string{"TERM", "COLORTERM", "NO_COLOR", "CLICOLOR", "CLICOLOR_FORCE", "TERM_PROGRAM", "TMUX"} {
			if v := getenv(k); v != "" {
				env = append(env, k+"="+v)
			}
		}
		d.ansi256 = colorprofile.Detect(out, env) >= colorprofile.ANSI256
	}
	locale := ""
	for _, k := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if locale = getenv(k); locale != "" {
			break
		}
	}
	l := strings.ToLower(locale)
	d.ascii = getenv("REQSCOPE_ASCII") == "1" || locale != "" && !strings.Contains(l, "utf-8") && !strings.Contains(l, "utf8")
	return d
}

// themeFile is the personal theme file. It lives in the user's config
// directory, never in a project.
type themeFile struct {
	Theme  string            `yaml:"theme"`
	Base   string            `yaml:"base"`
	Tokens map[string]string `yaml:"tokens"`
}

// resolveTheme finds and loads the user's theme. Anything wrong falls back
// to the terminal palette, with a warning naming the file and the problem.
func resolveTheme(getenv func(string) string, d display) (Theme, string) {
	path, explicit := "", false
	if v := getenv("REQSCOPE_THEME"); v != "" {
		if v == "terminal" {
			return terminalTheme(), ""
		}
		explicit = true
		path = v
		if !strings.ContainsRune(v, os.PathSeparator) && !strings.HasSuffix(v, ".yaml") {
			dir, err := configDir(getenv)
			if err != nil {
				return terminalTheme(), "Theme " + v + ": " + err.Error()
			}
			path = filepath.Join(dir, "reqscope", "themes", v+".yaml")
		}
	} else {
		dir, err := configDir(getenv)
		if err != nil {
			return terminalTheme(), ""
		}
		path = filepath.Join(dir, "reqscope", "theme.yaml")
	}
	th, err := loadTheme(path, d)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && !explicit {
			return terminalTheme(), ""
		}
		return terminalTheme(), "Theme file " + path + ": " + err.Error() + ". Using the terminal palette."
	}
	return th, ""
}

func configDir(getenv func(string) string) (string, error) {
	if dir := getenv("XDG_CONFIG_HOME"); dir != "" {
		return dir, nil
	}
	return os.UserConfigDir()
}

// loadTheme reads one theme file. Unset tokens keep their slot.
func loadTheme(path string, d display) (Theme, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return terminalTheme(), fmt.Errorf("not found: %w", os.ErrNotExist)
		}
		return terminalTheme(), err
	}
	var f themeFile
	if err := yaml.Unmarshal(data, &f); err != nil {
		return terminalTheme(), fmt.Errorf("not valid YAML: %v", err)
	}
	th := terminalTheme()
	if f.Theme == "terminal" && len(f.Tokens) == 0 {
		return th, nil
	}
	if f.Base != "" && f.Base != "terminal" {
		return terminalTheme(), fmt.Errorf("base %q is not supported; use base: terminal", f.Base)
	}
	slots := map[string]*token{
		"bg": &th.Bg, "text": &th.Text, "muted": &th.Muted, "faint": &th.Faint, "line": &th.Line,
		"accent": &th.Accent, "onAccent": &th.OnAccent, "ok": &th.OK, "warn": &th.Warn,
		"danger": &th.Danger, "info": &th.Info, "selection": &th.Selection,
	}
	for name, value := range f.Tokens {
		t, ok := slots[name]
		if !ok {
			return terminalTheme(), fmt.Errorf("unknown token %q", name)
		}
		if err := t.override(value, d); err != nil {
			return terminalTheme(), fmt.Errorf("token %s: %v", name, err)
		}
	}
	return th, nil
}

// override applies a value such as "6", "173", "#C9F24D", "bold" or
// "#C9F24D bold". A colour the terminal cannot show keeps the slot; given
// attributes replace the slot's.
func (t *token) override(value string, d display) error {
	var attrs []string
	for _, word := range strings.Fields(strings.ReplaceAll(value, ",", " ")) {
		switch word {
		case "bold", "dim", "reverse":
			attrs = append(attrs, word)
			continue
		}
		c, err := parseColour(word, d)
		if err != nil {
			return err
		}
		if c != nil {
			t.color = c
		}
	}
	if len(attrs) > 0 {
		t.bold, t.dim, t.reverse = false, false, false
		for _, a := range attrs {
			switch a {
			case "bold":
				t.bold = true
			case "dim":
				t.dim = true
			case "reverse":
				t.reverse = true
			}
		}
	}
	return nil
}

// parseColour returns nil when the terminal cannot show the colour, so the
// slot stays. Truecolour is never assumed: a hex value becomes the nearest
// 256-colour index.
func parseColour(word string, d display) (color.Color, error) {
	if strings.HasPrefix(word, "#") {
		if len(word) != 7 {
			return nil, fmt.Errorf("%q is not #RRGGBB", word)
		}
		n, err := strconv.ParseUint(word[1:], 16, 32)
		if err != nil {
			return nil, fmt.Errorf("%q is not #RRGGBB", word)
		}
		if !d.ansi256 {
			return nil, nil
		}
		rgb := color.RGBA{uint8(n >> 16), uint8(n >> 8), uint8(n), 0xff}
		return colorprofile.ANSI256.Convert(rgb), nil
	}
	n, err := strconv.Atoi(word)
	if err != nil || n < 0 || n > 255 {
		return nil, fmt.Errorf("%q is not an ANSI slot 0–15, a 256 index, #RRGGBB, bold, dim or reverse", word)
	}
	if n < 16 {
		return ansi.BasicColor(n), nil
	}
	if !d.ansi256 {
		return nil, nil
	}
	return ansi.IndexedColor(n), nil
}

// glyphs is the fixed glyph set with each one's ASCII fallback, used when
// the locale is not UTF-8 or REQSCOPE_ASCII=1. Fallbacks are one column wide
// like the glyphs, so layouts hold; truncation uses "..." through ellipsis.
var glyphs = map[string]string{
	"╭": "+", "╮": "+", "╰": "+", "╯": "+", "─": "-", "│": "|",
	"├": "+", "┤": "+", "┬": "+", "┴": "+",
	"✓": "v", "✕": "x", "✗": "x", "●": "*", "○": "o", "–": "-", "▲": "^",
	"ℹ": "i", "◆": "#", "▾": "v", "▸": ">", "›": ">", "‹": "<", "−": "-",
	"≡": "=", "┃": "#", "█": "_", "▌": ">", "◌": "*",
	"←": "<", "→": ">", "↑": "^", "↓": "v", "…": ".", "·": "-",
	"⠋": "|", "⠙": "/", "⠹": "-", "⠸": "\\", "⠼": "|", "⠴": "/", "⠦": "-", "⠧": "\\", "⠇": "|", "⠏": "/",
}

// spinnerFrames are the frames of a running job's spinner.
var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

var asciiGlyphs = func() *strings.Replacer {
	var pairs []string
	for g, a := range glyphs {
		pairs = append(pairs, g, a)
	}
	return strings.NewReplacer(pairs...)
}()

// toASCII swaps glyphs for their fallbacks when the terminal needs it.
func toASCII(s string) string {
	if !current.ascii {
		return s
	}
	return asciiGlyphs.Replace(s)
}

func ellipsis() string {
	if current.ascii {
		return "..."
	}
	return "…"
}
