package tui

import (
	"html"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// markdown lays out a description written in Markdown, as Postman notes and
// OpenAPI descriptions are, in lines at most width columns wide. It draws what
// descriptions use: headings, emphasis, code, links, lists, quotes, rules and
// tables. Anything else reads as the text it is. Plain text is drawn in base.
func markdown(text string, width int, base lipgloss.Style) [][]span {
	r := &mdRenderer{width: max(1, width), base: base}
	r.blocks(strings.Split(strings.ReplaceAll(strings.TrimSpace(text), "\r\n", "\n"), "\n"))
	return r.out
}

// markdownText renders a description as lines of text.
func markdownText(text string, width int, base lipgloss.Style) []string {
	var lines []string
	for _, l := range markdown(text, width, base) {
		var b strings.Builder
		for _, s := range l {
			b.WriteString(s.style.Render(s.text))
		}
		lines = append(lines, b.String())
	}
	return lines
}

var (
	mdFence     = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})")
	mdHeading   = regexp.MustCompile(`^ {0,3}(#{1,6})(?:[ \t]+(.*?))?(?:[ \t]+#+)?[ \t]*$`)
	mdRule      = regexp.MustCompile(`^ {0,3}(?:(?:-[ \t]*){3,}|(?:\*[ \t]*){3,}|(?:_[ \t]*){3,})$`)
	mdSetext    = regexp.MustCompile(`^ {0,3}(=+|-+)[ \t]*$`)
	mdItem      = regexp.MustCompile(`^([ \t]*)([-*+]|\d{1,9}[.)])(?:[ \t]+(.*))?$`)
	mdQuote     = regexp.MustCompile(`^ {0,3}> ?(.*)$`)
	mdDelimiter = regexp.MustCompile(`^[ \t]*\|?[ \t]*:?-+:?[ \t]*(\|[ \t]*:?-+:?[ \t]*)*\|?[ \t]*$`)
	mdBreak     = regexp.MustCompile(`(?i)^<br[ \t]*/?>`)
	mdAutolink  = regexp.MustCompile(`^<([a-zA-Z][a-zA-Z0-9+.-]{1,31}:[^<>\s]*|[^<>\s@]+@[^<>\s@]+\.[^<>\s@]+)>`)
)

type mdRenderer struct {
	width int
	base  lipgloss.Style
	out   [][]span
	// tight is set after a heading, so its text follows it directly.
	tight bool
	// itemIndent is where the last list item's text starts.
	itemIndent int
}

func mdIsItem(line string) bool { return mdItem.MatchString(line) && !mdRule.MatchString(line) }

func mdStartsBlock(line string) bool {
	return mdFence.MatchString(line) || mdHeading.MatchString(line) || mdQuote.MatchString(line) || mdRule.MatchString(line)
}

// mdContinues is whether a line carries on the paragraph above it inside
// a list item.
func mdContinues(line string) bool {
	return strings.TrimSpace(line) != "" && !mdIsItem(line) && !mdStartsBlock(line)
}

// gap separates a new block from the one before it.
func (r *mdRenderer) gap() {
	if !r.tight && len(r.out) > 0 && len(r.out[len(r.out)-1]) > 0 {
		r.out = append(r.out, nil)
	}
	r.tight = false
}

func (r *mdRenderer) blocks(lines []string) {
	var para []string
	flush := func() {
		if len(para) > 0 {
			r.gap()
			r.out = append(r.out, wrapSpans(r.inline(joinLines(para), r.base), r.width, nil, nil)...)
			para = nil
		}
	}
	// indents is the leading space of each open list level, nil outside a
	// list; prevBlank is whether the line before was empty.
	var indents []int
	prevBlank := false
	for i := 0; i < len(lines); i++ {
		line := strings.ReplaceAll(lines[i], "\t", "    ")
		blank := strings.TrimSpace(line) == ""
		item := mdIsItem(line)
		if indents != nil && !blank && !item {
			// An indented paragraph after a blank line carries on the item
			// above it; anything else ends the list.
			if leadingSpaces(line) == 0 || mdStartsBlock(line) {
				indents = nil
			} else {
				text := []string{line}
				for ; i+1 < len(lines) && mdContinues(lines[i+1]); i++ {
					text = append(text, lines[i+1])
				}
				r.continueItem(joinLines(text))
				prevBlank = false
				continue
			}
		}
		wasBlank := prevBlank
		prevBlank = blank
		switch {
		case blank:
			flush()
		case mdFence.MatchString(line):
			flush()
			i = r.code(lines, i)
		case len(para) > 0 && mdSetext.MatchString(line):
			text := joinLines(para)
			para = nil
			r.heading(text)
		case mdRule.MatchString(line):
			flush()
			r.gap()
			r.out = append(r.out, []span{sp(strings.Repeat(glyph("─", "-"), r.width), ruleStyle)})
		case mdHeading.MatchString(line):
			flush()
			m := mdHeading.FindStringSubmatch(line)
			r.heading(m[2])
		case mdQuote.MatchString(line):
			flush()
			var inner []string
			for ; i < len(lines) && mdQuote.MatchString(lines[i]); i++ {
				inner = append(inner, mdQuote.FindStringSubmatch(lines[i])[1])
			}
			i--
			r.gap()
			bar := sp(glyph("│", "|")+" ", ruleStyle)
			for _, l := range markdown(strings.Join(inner, "\n"), r.width-2, r.base) {
				r.out = append(r.out, append([]span{bar}, l...))
			}
		case item:
			flush()
			if indents == nil || wasBlank {
				r.gap()
			}
			// The item's text runs on over the lines that follow it.
			text := []string{mdItem.FindStringSubmatch(line)[3]}
			for ; i+1 < len(lines) && mdContinues(lines[i+1]); i++ {
				text = append(text, lines[i+1])
			}
			indents = r.item(line, joinLines(text), indents)
		case strings.Contains(line, "|") && i+1 < len(lines) && strings.Contains(lines[i+1], "|") && mdDelimiter.MatchString(lines[i+1]):
			flush()
			i = r.table(lines, i)
		default:
			para = append(para, line)
		}
	}
	flush()
}

// heading is bold at every level: a pane has no room for sizes.
func (r *mdRenderer) heading(text string) {
	r.gap()
	style := r.base.Faint(false).Bold(true)
	r.out = append(r.out, wrapSpans(r.inline(strings.TrimSpace(text), style), r.width, nil, nil)...)
	r.tight = true
}

// code draws a fenced block as written, wrapped rather than cut, and
// returns the index of its closing fence.
func (r *mdRenderer) code(lines []string, start int) int {
	fence := mdFence.FindStringSubmatch(lines[start])[1]
	indent := "  "
	r.gap()
	i := start + 1
	for ; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if strings.HasPrefix(t, fence[:3]) && strings.Trim(t, fence[:1]) == "" && len(t) >= len(fence) {
			break
		}
		text := strings.ReplaceAll(lines[i], "\t", "    ")
		if text == "" {
			r.out = append(r.out, nil)
			continue
		}
		for _, part := range strings.Split(ansi.Hardwrap(text, max(1, r.width-len(indent)), true), "\n") {
			r.out = append(r.out, []span{plain(indent), sp(part, accent)})
		}
	}
	return i
}

// item draws one list item with a hanging indent. indents is the leading
// space of each open level, outermost first.
func (r *mdRenderer) item(line, text string, indents []int) []int {
	m := mdItem.FindStringSubmatch(line)
	lead := len(m[1])
	for len(indents) > 0 && lead < indents[len(indents)-1] {
		indents = indents[:len(indents)-1]
	}
	if len(indents) == 0 || lead > indents[len(indents)-1] {
		indents = append(indents, lead)
	}
	depth := len(indents) - 1
	marker := m[2]
	if marker == "-" || marker == "*" || marker == "+" {
		marker = glyph("•", "-")
	}
	pad := strings.Repeat("  ", depth)
	first := []span{plain(pad), sp(marker+" ", r.base)}
	r.itemIndent = len(pad) + ansi.StringWidth(marker) + 1
	rest := []span{plain(strings.Repeat(" ", r.itemIndent))}
	r.out = append(r.out, wrapSpans(r.inline(text, r.base), r.width, first, rest)...)
	return indents
}

// continueItem adds a later paragraph to the list item above it.
func (r *mdRenderer) continueItem(text string) {
	r.gap()
	rest := []span{plain(strings.Repeat(" ", r.itemIndent))}
	r.out = append(r.out, wrapSpans(r.inline(text, r.base), r.width, rest, rest)...)
}

// table lines up a table's columns when they fit, and otherwise writes
// each row as its cells in turn. It returns the index of the last row.
func (r *mdRenderer) table(lines []string, start int) int {
	rows := [][]string{mdCells(lines[start])}
	i := start + 2
	for ; i < len(lines) && strings.TrimSpace(lines[i]) != "" && strings.Contains(lines[i], "|"); i++ {
		rows = append(rows, mdCells(lines[i]))
	}
	cells := make([][][]span, len(rows))
	var widths []int
	for y, row := range rows {
		style := r.base
		if y == 0 {
			style = r.base.Faint(false).Bold(true)
		}
		for x, cell := range row {
			spans := flatten(r.inline(cell, style))
			cells[y] = append(cells[y], spans)
			if x >= len(widths) {
				widths = append(widths, 0)
			}
			widths[x] = max(widths[x], spansWidth(spans))
		}
	}
	total := 2 * (len(widths) - 1)
	for _, w := range widths {
		total += w
	}
	r.gap()
	for _, row := range cells {
		if total <= r.width {
			var line []span
			for x, cell := range row {
				line = append(line, cell...)
				if x < len(row)-1 {
					line = append(line, plain(strings.Repeat(" ", widths[x]-spansWidth(cell)+2)))
				}
			}
			r.out = append(r.out, line)
			continue
		}
		var line []span
		for x, cell := range row {
			if x > 0 {
				line = append(line, sp(" · ", ruleStyle))
			}
			line = append(line, cell...)
		}
		r.out = append(r.out, wrapSpans(line, r.width, nil, nil)...)
	}
	return i - 1
}

// mdCells splits a table row on the pipes that are not escaped.
func mdCells(line string) []string {
	line = strings.TrimSpace(line)
	line = strings.TrimPrefix(line, "|")
	if strings.HasSuffix(line, "|") && !strings.HasSuffix(line, "\\|") {
		line = line[:len(line)-1]
	}
	var cells []string
	var b strings.Builder
	for i := 0; i < len(line); i++ {
		switch {
		case line[i] == '\\' && i+1 < len(line) && line[i+1] == '|':
			b.WriteByte('|')
			i++
		case line[i] == '|':
			cells = append(cells, strings.TrimSpace(b.String()))
			b.Reset()
		default:
			b.WriteByte(line[i])
		}
	}
	return append(cells, strings.TrimSpace(b.String()))
}

// joinLines joins a paragraph's lines: a line ending in two spaces or a
// backslash breaks there, any other line runs on.
func joinLines(lines []string) string {
	var b strings.Builder
	for i, l := range lines {
		if i == len(lines)-1 {
			b.WriteString(strings.TrimSpace(l))
			break
		}
		hard := strings.HasSuffix(l, "  ") || strings.HasSuffix(strings.TrimRight(l, " "), "\\")
		l = strings.TrimSpace(l)
		if hard {
			b.WriteString(strings.TrimSuffix(l, "\\") + "\n")
		} else {
			b.WriteString(l + " ")
		}
	}
	return b.String()
}

func leadingSpaces(s string) int { return len(s) - len(strings.TrimLeft(s, " ")) }

// glyph is the drawing character, or its ASCII stand-in.
func glyph(unicode, ascii string) string {
	if current.ascii {
		return ascii
	}
	return unicode
}

// mdBreakSpan marks a line break inside a run of inline spans.
const mdBreakSpan = "\n"

// inline turns a paragraph's emphasis, code and links into spans.
func (r *mdRenderer) inline(s string, style lipgloss.Style) []span {
	var out []span
	var text strings.Builder
	emit := func() {
		if text.Len() > 0 {
			out = append(out, sp(html.UnescapeString(text.String()), style))
			text.Reset()
		}
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\n':
			emit()
			out = append(out, sp(mdBreakSpan, style))
			i++
			continue
		case c == '\\' && i+1 < len(s) && isASCIIPunct(s[i+1]):
			text.WriteByte(s[i+1])
			i += 2
			continue
		case c == '`':
			n := runLength(s, i, '`')
			if end := closingTicks(s, i+n, n); end >= 0 {
				emit()
				code := s[i+n : end]
				if len(code) > 1 && code[0] == ' ' && code[len(code)-1] == ' ' && strings.TrimSpace(code) != "" {
					code = code[1 : len(code)-1]
				}
				if current.noColor {
					code = "`" + code + "`"
				}
				out = append(out, sp(code, accent))
				i = end + n
				continue
			}
			text.WriteString(s[i : i+n])
			i += n
			continue
		case c == '<':
			if m := mdBreak.FindString(s[i:]); m != "" {
				emit()
				out = append(out, sp(mdBreakSpan, style))
				i += len(m)
				continue
			}
			if m := mdAutolink.FindStringSubmatch(s[i:]); m != nil {
				emit()
				out = append(out, sp(strings.TrimPrefix(m[1], "mailto:"), style.Underline(true)))
				i += len(m[0])
				continue
			}
		case c == '[' || (c == '!' && i+1 < len(s) && s[i+1] == '['):
			open := i
			if c == '!' {
				open++
			}
			if label, url, end, ok := mdLink(s, open); ok {
				emit()
				out = append(out, r.link(label, url, style)...)
				i = end
				continue
			}
		case c == '*' || c == '_' || c == '~':
			n := runLength(s, i, c)
			if c == '~' && n != 2 {
				break
			}
			size := min(n, 2)
			if end := closingDelimiter(s, i, size, c); end >= 0 {
				emit()
				inner := s[i+size : end]
				next := style.Italic(true)
				switch {
				case c == '~':
					next = style.Strikethrough(true)
				case size == 2:
					next = style.Faint(false).Bold(true)
				}
				out = append(out, r.inline(inner, next)...)
				i = end + size
				continue
			}
			text.WriteString(s[i : i+n])
			i += n
			continue
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		text.WriteString(s[i : i+size])
		i += size
	}
	emit()
	return out
}

// link is a link's text followed by where it goes, unless the text says it
// already or the target is a place on the same page.
func (r *mdRenderer) link(label, url string, style lipgloss.Style) []span {
	text := r.inline(label, style)
	if strings.TrimSpace(label) == "" {
		text = nil
	}
	if url == "" || strings.HasPrefix(url, "#") {
		return text
	}
	shown := strings.TrimPrefix(url, "mailto:")
	if plainText(text) == shown || plainText(text) == url {
		return text
	}
	if text == nil {
		return []span{sp(shown, style.Underline(true))}
	}
	return append(text, sp(" ("+shown+")", faint))
}

// mdLink reads [label](url "title") starting at the opening bracket.
func mdLink(s string, open int) (label, url string, end int, ok bool) {
	depth := 0
	closeAt := -1
	for j := open; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				closeAt = j
			}
		}
		if closeAt >= 0 {
			break
		}
	}
	if closeAt < 0 || closeAt+1 >= len(s) || s[closeAt+1] != '(' {
		return "", "", 0, false
	}
	depth = 0
	for j := closeAt + 1; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				target := strings.TrimSpace(s[closeAt+2 : j])
				if k := strings.IndexAny(target, " \t"); k >= 0 {
					target = target[:k]
				}
				target = strings.TrimSuffix(strings.TrimPrefix(target, "<"), ">")
				return s[open+1 : closeAt], target, j + 1, true
			}
		}
	}
	return "", "", 0, false
}

// closingDelimiter finds where emphasis opened at i with size marks ends:
// the opener must touch text, and underscores must not sit inside a word.
func closingDelimiter(s string, i, size int, c byte) int {
	after := i + size
	if after >= len(s) || unicode.IsSpace(rune(s[after])) {
		return -1
	}
	if c == '_' && i > 0 && isWordByte(s[i-1]) {
		return -1
	}
	for j := after + 1; j+size <= len(s); j++ {
		switch {
		case s[j] == '\\':
			j++
			continue
		case s[j] == '`':
			n := runLength(s, j, '`')
			if end := closingTicks(s, j+n, n); end >= 0 {
				j = end + n - 1
			}
			continue
		case s[j] != c:
			continue
		}
		n := runLength(s, j, c)
		if unicode.IsSpace(rune(s[j-1])) {
			j += n - 1
			continue
		}
		if c == '_' && j+n < len(s) && isWordByte(s[j+n]) {
			j += n - 1
			continue
		}
		if n == size || (n > size && size == 1 && n == 3) {
			if n == 3 {
				return j + 2
			}
			return j
		}
		if n > size && size == 2 {
			return j + n - 2
		}
		j += n - 1
	}
	return -1
}

func closingTicks(s string, from, n int) int {
	for j := from; j < len(s); j++ {
		if s[j] == '`' {
			m := runLength(s, j, '`')
			if m == n {
				return j
			}
			j += m - 1
		}
	}
	return -1
}

func runLength(s string, i int, c byte) int {
	n := 0
	for i+n < len(s) && s[i+n] == c {
		n++
	}
	return n
}

func isWordByte(b byte) bool {
	return b >= 0x80 || b == '_' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isASCIIPunct(b byte) bool {
	return strings.IndexByte("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", b) >= 0
}

func plainText(spans []span) string {
	var b strings.Builder
	for _, s := range spans {
		b.WriteString(s.text)
	}
	return b.String()
}

func spansWidth(spans []span) int { return ansi.StringWidth(plainText(spans)) }

// flatten turns line breaks into spaces, for a table cell.
func flatten(spans []span) []span {
	for i, s := range spans {
		if s.text == mdBreakSpan {
			spans[i].text = " "
		}
	}
	return spans
}

// wrapSpans fills lines up to width with words from spans, breaking only
// at spaces unless a word is wider than a line. first starts the first line
// and rest every line after it.
func wrapSpans(spans []span, width int, first, rest []span) [][]span {
	var lines [][]span
	cur := append([]span{}, first...)
	used := spansWidth(first)
	words := false
	var space *span
	newLine := func() {
		lines = append(lines, cur)
		cur = append([]span{}, rest...)
		used = spansWidth(rest)
		words, space = false, nil
	}
	// A word is the text between spaces, which may cross styles.
	var word []span
	addWord := func() {
		if len(word) == 0 {
			return
		}
		w := spansWidth(word)
		if words && used+1+w > width {
			newLine()
		}
		if words && space != nil {
			cur = append(cur, *space)
			used++
		}
		for _, s := range word {
			text := s.text
			for text != "" {
				room := width - used
				if room <= 0 && (words || used > spansWidth(rest)) {
					newLine()
					room = width - used
				}
				part := ansi.Truncate(text, max(1, room), "")
				if part == "" {
					_, size := utf8.DecodeRuneInString(text)
					part = text[:size]
				}
				cur = append(cur, sp(part, s.style))
				used += ansi.StringWidth(part)
				text = text[len(part):]
				words = true
			}
		}
		word, space = nil, nil
	}
	for _, s := range spans {
		if s.text == mdBreakSpan {
			addWord()
			newLine()
			continue
		}
		start := 0
		for i, r := range s.text {
			if !unicode.IsSpace(r) {
				continue
			}
			if i > start {
				word = append(word, sp(s.text[start:i], s.style))
			}
			addWord()
			if words {
				gap := sp(" ", s.style)
				space = &gap
			}
			start = i + utf8.RuneLen(r)
		}
		if start < len(s.text) {
			word = append(word, sp(s.text[start:], s.style))
		}
	}
	addWord()
	if words || len(lines) == 0 || len(cur) > len(rest) {
		lines = append(lines, cur)
	}
	return lines
}
