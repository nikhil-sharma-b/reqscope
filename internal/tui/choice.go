package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// A Choice list is how the person picks between outcomes: ↑↓ move, enter
// picks, esc backs out. The safe option is selected when it opens, and a
// destructive option is never selected first and names its consequence.
// No option sits on a single letter, so a stray key never picks one.
type choiceOption struct {
	label string
	// consequence follows a destructive option's label, in warn.
	consequence string
	// description is a second, muted line under the label.
	description string
	// tag follows the label, muted; meta sits on the right, muted.
	tag, meta string
	// danger draws the label in the danger colour, as production is.
	danger bool
	// gap sets the option apart from those above it with a blank line.
	gap         bool
	destructive bool
	// disabled lists an option that cannot be picked now, in faint, with
	// its description saying why; ↑↓ pass over it.
	disabled bool
	// run is what picking the option does; nil just closes the list.
	run func(m *Model) tea.Cmd
}

// choiceModal shows a Choice list as an overlay, with lines above the options
// saying what is at stake.
type choiceModal struct {
	title       string
	lines       []string
	below       []string
	options     []choiceOption
	cursor      int
	pos         string
	belowScroll int
	// back is the overlay that was open before this one, restored on close.
	back modal
	// quit marks the question q asks over unsaved edits, which stays
	// answerable on the too-small screen.
	quit bool
	// enterLabel and escLabel word the keys line; choose and cancel by
	// default.
	enterLabel, escLabel string
	// cancel runs when esc backs out, after the overlay closes.
	cancel func(m *Model) tea.Cmd
	// other takes a typed key the list has no use for, as an actions
	// menu sends it to the command search.
	other func(m *Model, msg tea.KeyPressMsg) tea.Cmd
	// bleed draws the list one cell in from where it is placed, with the
	// selection fill reaching into that cell, as single-column screens do.
	bleed bool
}

// open selects the first safe option and returns the list ready to show.
func (c *choiceModal) open() *choiceModal {
	c.cursor = 0
	for i, o := range c.options {
		if !o.destructive && !o.disabled {
			c.cursor = i
			break
		}
	}
	return c
}

// quitting is true for the question q asks over unsaved edits.
func (c *choiceModal) quitting() bool { return c.quit }

func (c *choiceModal) preferredWidth() int { return 64 }
func (c *choiceModal) scrollNote() string  { return c.pos }

// update moves with ↑↓ or j k and picks with enter; esc picks nothing.
func (c *choiceModal) update(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	if from := c.cursor; moveChoice(&c.cursor, len(c.options), msg.String()) {
		// Keep moving past options that cannot be picked; stay put when
		// none further on can be.
		step := c.cursor - from
		for step != 0 && c.cursor >= 0 && c.cursor < len(c.options) && c.options[c.cursor].disabled {
			c.cursor += step
		}
		if c.cursor < 0 || c.cursor >= len(c.options) || c.options[c.cursor].disabled {
			c.cursor = from
		}
		return nil
	}
	switch msg.String() {
	case "pgup":
		c.belowScroll--
	case "pgdown":
		c.belowScroll++
	case "esc":
		m.modal = c.back
		if c.cancel != nil {
			return c.cancel(m)
		}
	case "enter":
		if c.options[c.cursor].disabled {
			return nil
		}
		m.modal = c.back
		if run := c.options[c.cursor].run; run != nil {
			return run(m)
		}
	default:
		if c.other != nil && msg.Text != "" {
			return c.other(m, msg)
		}
	}
	return nil
}

// content draws the lines, then each option: the selected one on the
// selection fill, a destructive one with its consequence in warn.
func (c *choiceModal) content(m *Model, width, height int) (string, []string, []string) {
	var body []string
	lead, inner := "", width
	if c.bleed {
		lead, inner = " ", width-1
	}
	for _, line := range c.lines {
		for _, l := range wrapStyled(line, inner) {
			body = append(body, lead+l)
		}
	}
	if len(body) > 0 {
		body = append(body, "")
	}
	selectedRow := 0
	for i, o := range c.options {
		if i == c.cursor {
			selectedRow = len(body)
		}
		body = append(body, o.inset(i == c.cursor, width, c.bleed)...)
	}
	var footer []string
	var footerPos string
	if len(c.below) > 0 {
		for _, line := range c.below {
			for _, l := range wrapStyled(line, inner) {
				footer = append(footer, lead+l)
			}
		}
		footer = scrollLines(footer, &c.belowScroll, max(1, height/2), &footerPos)
		footer = append([]string{""}, footer...)
	}
	// Keep the preview in view as the selection moves through long lists.
	listHeight := max(1, height-len(footer))
	scroll := max(0, selectedRow-listHeight+1)
	body = append(scrollLines(body, &scroll, listHeight, &c.pos), footer...)
	enter, esc := c.enterLabel, c.escLabel
	if enter == "" {
		enter = "choose"
	}
	if esc == "" {
		esc = "cancel"
	}
	hints := []string{hint("enter", enter), hint("↑↓", "move"), hint("esc", esc)}
	if footerPos != "" {
		hints = append(hints, hint("pg↑↓", "preview"))
	}
	return c.title, body, hints
}

// gutter is the marker column of a row: › on the selected one.
func gutter(selected bool) string {
	if selected {
		return "› "
	}
	return "  "
}

// rows draws one option: the selected one on the selection fill, a
// destructive one with its consequence in warn, then its description.
func (o choiceOption) rows(selected bool, width int) []string {
	return o.inset(selected, width, false)
}

// inset is rows, one cell in when bleed is set, with the fill of the selected
// option reaching into that cell.
func (o choiceOption) inset(selected bool, width int, bleed bool) []string {
	var body []string
	lead := ""
	if bleed {
		lead = " "
	}
	style := lipglossPlain
	if o.danger {
		style = badStyle
	}
	if o.disabled {
		style = faint
	}
	if selected {
		style = style.Bold(true)
	}
	if o.gap {
		body = append(body, "")
	}
	spans := []span{plain(lead), sp(gutter(selected), accent), sp(o.label, style)}
	if o.tag != "" {
		spans = append(spans, sp(o.tag, quiet))
	}
	if o.destructive && o.consequence != "" {
		spans = append(spans, plain(" — "), sp(o.consequence, warnStyle))
	}
	if o.meta != "" {
		used := 0
		for _, s := range spans {
			used += ansi.StringWidth(s.text)
		}
		if room := width - used - 2; room >= 8 {
			meta := middle(o.meta, room)
			spans = append(spans, plain(strings.Repeat(" ", width-used-ansi.StringWidth(meta))), sp(meta, quiet))
		}
	}
	body = append(body, row(spans, width, selected))
	if o.description != "" {
		body = append(body, lead+"  "+quiet.Render(clip(o.description, width-2-len(lead))))
	}
	return body
}

// moveChoice moves a Choice list's cursor for ↑↓ or j k and reports whether
// the key was one of them.
func moveChoice(cursor *int, n int, key string) bool {
	switch key {
	case "up", "k":
		*cursor = max(0, *cursor-1)
	case "down", "j":
		*cursor = min(n-1, *cursor+1)
	default:
		return false
	}
	return true
}
