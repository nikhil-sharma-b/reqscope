package tui

import (
	"image/color"
	"regexp"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Every colour is a slot in the user's terminal palette, never a fixed hex
// value, so the screens look like the rest of their terminal. A Theme maps each
// token to a slot or an SGR attribute; a personal theme file may override any
// of them. Fills are reserved for the selection row, status badges and the
// production chip, and all three are reverse video.

// token is one Theme entry: an optional colour (nil is the terminal's default)
// and the attributes drawn with it.
type token struct {
	color              color.Color
	bold, dim, reverse bool
}

// Theme is the full token set, as tabled on 01 Foundations.
type Theme struct {
	Bg, Text, Muted, Faint, Line, Accent, OnAccent token
	OK, Warn, Danger, Info, Selection              token
}

// terminalTheme is the default: the terminal's own 16-colour palette.
func terminalTheme() Theme {
	return Theme{
		Muted:     token{dim: true},
		Faint:     token{color: ansi.BrightBlack},
		Line:      token{color: ansi.BrightBlack},
		Accent:    token{color: ansi.Cyan},
		OK:        token{color: ansi.Green},
		Warn:      token{color: ansi.Yellow},
		Danger:    token{color: ansi.Red},
		Info:      token{color: ansi.Blue},
		Selection: token{reverse: true},
	}
}

// display is what the terminal can show.
type display struct {
	noColor bool // NO_COLOR or TERM=dumb: drop every colour SGR
	ansi256 bool // the terminal reports 256 colours
	ascii   bool // the locale is not UTF-8, or REQSCOPE_ASCII=1
}

var current display

// ground is the active theme's screen background and text colour.
var ground [2]color.Color

// themeGround is the colours the terminal is asked to use for its own
// background and foreground: nil, the terminal's, unless a theme sets them.
func themeGround() (bg, fg color.Color) {
	if current.noColor {
		return nil, nil
	}
	return ground[0], ground[1]
}

var (
	quiet, faint, ruleStyle, accent, accentBold, bold lipgloss.Style
	okStyle, warnStyle, badStyle, infoStyle           lipgloss.Style
	getStyle, postStyle, putStyle, patchStyle         lipgloss.Style
	delStyle, neutralStyle, selBG                     lipgloss.Style
	okBadge, warnBadge, badBadge, infoBadge, prod     lipgloss.Style
	cursorStyle, borderStyle, tabPill, keyStyle       lipgloss.Style
	selection                                         token
	onAccent                                          token
)

// lipglossStyle lets files that only pass styles around skip the import.
type lipglossStyle = lipgloss.Style

// lipglossPlain is the terminal's own colours.
var lipglossPlain lipgloss.Style

func init() { applyTheme(terminalTheme(), display{}) }

// paint draws text in a token.
func paint(t token) lipgloss.Style {
	s := lipgloss.NewStyle().Bold(t.bold).Faint(t.dim).Reverse(t.reverse)
	if t.color != nil && !current.noColor {
		s = s.Foreground(t.color)
	}
	return s
}

// badge is a reversed fill in the token's colour. A custom onAccent becomes
// the text colour, since reverse swaps it into the foreground.
func badge(t token) lipgloss.Style {
	s := paint(t).Bold(true).Reverse(true).Padding(0, 1)
	if onAccent.color != nil && !current.noColor {
		s = s.Background(onAccent.color)
	}
	return s
}

// selectedStyle lays the selection token over a style.
func selectedStyle(s lipgloss.Style) lipgloss.Style {
	if selection.reverse {
		s = s.Reverse(true)
	}
	if selection.bold {
		s = s.Bold(true)
	}
	if selection.color != nil && !current.noColor {
		s = s.Background(selection.color)
	}
	return s
}

// applyTheme rebuilds every style from a theme and the terminal's abilities.
func applyTheme(th Theme, d display) {
	current = d
	ground = [2]color.Color{th.Bg.color, th.Text.color}
	selection, onAccent = th.Selection, th.OnAccent
	lipglossPlain = paint(th.Text)
	quiet = paint(th.Muted)
	faint = paint(th.Faint)
	ruleStyle = paint(th.Line)
	borderStyle = paint(th.Line)
	accent = paint(th.Accent)
	accentBold = paint(th.Accent).Bold(true)
	keyStyle = accentBold
	bold = paint(th.Text).Bold(true)
	okStyle, warnStyle, badStyle, infoStyle = paint(th.OK), paint(th.Warn), paint(th.Danger), paint(th.Info)
	// Methods take the design's tokens: reads ok, creates info, changes
	// warn, deletes danger.
	getStyle = okStyle.Bold(true)
	postStyle = infoStyle.Bold(true)
	putStyle = warnStyle.Bold(true)
	patchStyle = warnStyle.Bold(true)
	delStyle = badStyle.Bold(true)
	neutralStyle = quiet.Bold(true)
	selBG = selectedStyle(lipgloss.NewStyle())
	okBadge, infoBadge, warnBadge, badBadge = badge(th.OK), badge(th.Info), badge(th.Warn), badge(th.Danger)
	prod = badge(th.Danger)
	tabPill = badge(th.Accent)
	cursorStyle = lipgloss.NewStyle().Reverse(true)
}

func methodStyle(method string) lipgloss.Style {
	switch strings.ToUpper(method) {
	case "GET":
		return getStyle
	case "POST":
		return postStyle
	case "PUT":
		return putStyle
	case "PATCH":
		return patchStyle
	case "DELETE":
		return delStyle
	}
	return neutralStyle
}

// statusBadge is the loudest thing on screen: the answer to "did it work?".
func statusBadge(code int, text string) string {
	switch {
	case code >= 500:
		return badBadge.Render("✕ " + text)
	case code >= 400:
		return warnBadge.Render("✕ " + text)
	case code >= 300:
		return infoBadge.Render("→ " + text)
	case code >= 200:
		return okBadge.Render("✓ " + text)
	case code >= 100:
		return infoBadge.Render("· " + text)
	}
	return badBadge.Render("✕ " + text)
}

func statusStyle(code int) lipgloss.Style {
	switch {
	case code >= 500 || code == 0:
		return badStyle
	case code >= 400:
		return warnStyle
	case code >= 300:
		return infoStyle
	}
	return okStyle
}

var pathParam = regexp.MustCompile(`\{[^{}]+\}`)

// styledPath sets template parameters in the accent colour: they are the
// parts of a path a person has to fill in.
func styledPath(path string, base lipgloss.Style) string {
	locs := pathParam.FindAllStringIndex(path, -1)
	if len(locs) == 0 {
		return base.Render(path)
	}
	var b strings.Builder
	last := 0
	for _, loc := range locs {
		b.WriteString(base.Render(path[last:loc[0]]))
		b.WriteString(accent.Render(path[loc[0]:loc[1]]))
		last = loc[1]
	}
	b.WriteString(base.Render(path[last:]))
	return b.String()
}

// pad truncates or pads to exactly width terminal columns.
func pad(text string, width int) string {
	if width <= 0 {
		return ""
	}
	if ansi.StringWidth(text) > width {
		text = ansi.Truncate(text, width, ellipsis())
	}
	return text + strings.Repeat(" ", max(0, width-ansi.StringWidth(text)))
}

// clip truncates without padding.
func clip(text string, width int) string {
	if width <= 0 {
		return ""
	}
	if ansi.StringWidth(text) > width {
		return ansi.Truncate(text, width, ellipsis())
	}
	return text
}

// block forces lines into an exact width × height rectangle.
func block(lines []string, width, height int) []string {
	out := make([]string, height)
	for i := range out {
		if i < len(lines) {
			out[i] = pad(lines[i], width)
		} else {
			out[i] = strings.Repeat(" ", max(0, width))
		}
	}
	return out
}

// beside joins two rectangles with a quiet vertical rule.
func beside(left, right []string, lw, rw, height int) []string {
	l, r := block(left, lw, height), block(right, rw, height)
	sep := ruleStyle.Render("│")
	out := make([]string, height)
	for i := range out {
		out[i] = l[i] + sep + r[i]
	}
	return out
}

func rule(width int) string { return ruleStyle.Render(strings.Repeat("─", max(0, width))) }

// heading opens a section inside a pane: the name in the accent colour and a
// quiet rule to the edge, so sections read as separate blocks at a glance.
func heading(title string, width int) string {
	t := accentBold.Render(title)
	return t + " " + rule(width-ansi.StringWidth(title)-1)
}

// pane is one rounded box on a screen. The focused pane has the accent
// border and a bold accent title that names the other pane and the key that
// moves there; the other pane has a line border and a muted title.
type pane struct {
	title string
	// count follows the title, muted: how many rows the pane holds.
	count string
	// other is "tab › Preview": shown only while the pane is focused.
	other  string
	lines  []string
	scroll scrollInfo
	// rangeInTitle is set when the title already says which lines show.
	rangeInTitle bool
	focused      bool
	// flush starts the lines right inside the left edge, for lists whose
	// first column is the › marker; other panes keep one cell of padding.
	flush bool
}

// scrollInfo is where a scrolled pane is: its first visible line, how many
// lines fit and how many there are.
type scrollInfo struct{ offset, height, total int }

// scrolls is true when there is more than fits.
func (s scrollInfo) scrolls() bool { return s.height > 0 && s.total > s.height }

// note is "first–last of total" for the pane's top edge.
func (s scrollInfo) note() string {
	if !s.scrolls() {
		return ""
	}
	last := min(s.total, s.offset+s.height)
	return quiet.Render(strconv.Itoa(s.offset+1) + "–" + strconv.Itoa(last) + " of " + strconv.Itoa(s.total))
}

// track is row i of a scroll track n rows tall: the thumb where the visible
// lines are, a thin line elsewhere.
func (s scrollInfo) track(i, n int) string {
	if !s.scrolls() || n <= 0 {
		return " "
	}
	size := max(1, n*s.height/s.total)
	start := min(n-size, s.offset*n/s.total)
	if s.offset+s.height >= s.total {
		start = n - size
	}
	if i >= start && i < start+size {
		return quiet.Render("┃")
	}
	return ruleStyle.Render("│")
}

// drawPane draws p as exactly width × height: a title row set into the top
// edge in line with the content, the scroll range at its right end, and a
// one-cell track inside the right edge when the content scrolls.
func drawPane(p pane, width, height int) []string {
	if width < 6 || height < 3 {
		return block(p.lines, width, height)
	}
	edge, name := borderStyle, quiet
	if p.focused {
		edge, name = accent, accentBold
	}
	inner := width - 2
	title := name.Render(clip(p.title, max(1, inner-4)))
	if p.count != "" {
		title += " " + quiet.Render(p.count)
	}
	if p.focused && p.other != "" {
		title += "  " + faint.Render(p.other)
	}
	title = clip(title, max(1, inner-4))
	top := edge.Render("╭─") + title + " "
	used := 3 + ansi.StringWidth(title)
	note := p.scroll.note()
	if p.rangeInTitle {
		note = ""
	}
	if note != "" && used+ansi.StringWidth(note)+4 <= inner+1 {
		fill := inner - used - ansi.StringWidth(note) - 2
		top += edge.Render(strings.Repeat("─", fill)) + " " + note + " " + edge.Render("─╮")
	} else {
		top += edge.Render(strings.Repeat("─", max(0, inner-used+1)) + "╮")
	}
	rows := height - 2
	lead, room := " ", inner-2
	if p.flush {
		lead, room = "", inner-1
	}
	// The track takes the last column only while there is more to scroll to.
	if !p.scroll.scrolls() {
		room++
	}
	body := block(p.lines, room, rows)
	out := []string{top}
	side := edge.Render("│")
	for i, line := range body {
		track := ""
		if p.scroll.scrolls() {
			track = p.scroll.track(i, rows)
		}
		out = append(out, side+lead+line+track+side)
	}
	return append(out, edge.Render("╰"+strings.Repeat("─", inner)+"╯"))
}

// edgeNote is a horizontal edge width columns wide with note set near its
// right end, or a plain edge when the note does not fit.
func edgeNote(note string, width int, edge lipgloss.Style) string {
	w := ansi.StringWidth(note)
	if note == "" || w+6 > width {
		return edge.Render(strings.Repeat("─", width))
	}
	return edge.Render(strings.Repeat("─", width-w-3)) + " " + note + " " + edge.Render("─")
}

// scrollPos says which lines of a scrolled view are on show, with arrows for
// the directions there is more. It is empty when everything fits.
func scrollPos(scroll, height, total int) string {
	if total <= height || height <= 0 {
		return ""
	}
	arrows := ""
	if scroll > 0 {
		arrows += "↑"
	}
	if scroll+height < total {
		arrows += "↓"
	}
	last := min(total, scroll+height)
	return keyStyle.Render(arrows) + " " + quiet.Render(strconv.Itoa(scroll+1)+"–"+strconv.Itoa(last)+" of "+strconv.Itoa(total))
}

// split divides width between two panes with one blank column between
// them: 59 and 60 at the reference width of 120.
func split(width int) (left, right int) {
	left = (width - 1) / 2
	return left, width - left - 1
}

// join lays rectangles of equal height side by side.
func join(height int, parts ...[]string) []string {
	out := make([]string, height)
	for _, p := range parts {
		for i := range out {
			if i < len(p) {
				out[i] += p[i]
			}
		}
	}
	return out
}

// hint renders one key and what it does, as the footer and modals show them.
func hint(key, label string) string {
	return keyStyle.Render(key) + " " + faint.Render(label)
}

// span is a run of text in one style. Rows are built from spans so the
// selection band can be laid under every span: a style rendered inside another
// would reset the band's background part way along the row.
type span struct {
	text  string
	style lipgloss.Style
}

func sp(text string, style lipgloss.Style) span { return span{text, style} }
func plain(text string) span                    { return span{text, lipgloss.NewStyle()} }

// row renders spans into exactly width columns, truncating the last visible
// span with an ellipsis. A selected row carries the band across its width.
func row(spans []span, width int, selected bool) string {
	var b strings.Builder
	used := 0
	for _, s := range spans {
		if used >= width {
			break
		}
		text := s.text
		w := ansi.StringWidth(text)
		if used+w > width {
			text = ansi.Truncate(text, width-used, ellipsis())
			w = ansi.StringWidth(text)
		}
		if text == "" {
			continue
		}
		style := s.style
		if selected {
			style = selectedStyle(style)
		}
		b.WriteString(style.Render(text))
		used += w
	}
	if used < width {
		fill := strings.Repeat(" ", width-used)
		if selected {
			fill = selBG.Render(fill)
		}
		b.WriteString(fill)
	}
	return b.String()
}

func humanBytes(n int) string {
	switch {
	case n >= 1<<20:
		return strconv.FormatFloat(float64(n)/(1<<20), 'f', 1, 64) + " MB"
	case n >= 1<<10:
		return strconv.FormatFloat(float64(n)/(1<<10), 'f', 1, 64) + " kB"
	}
	return strconv.Itoa(n) + " B"
}
