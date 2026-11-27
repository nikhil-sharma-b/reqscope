package tui

import (
	tea "charm.land/bubbletea/v2"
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
	destructive bool
	// run is what picking the option does; nil just closes the list.
	run func(m *Model) tea.Cmd
}

// choiceModal shows a Choice list as an overlay, with lines above the options
// saying what is at stake.
type choiceModal struct {
	title   string
	lines   []string
	options []choiceOption
	cursor  int
	// back is the overlay that was open before this one, restored on close.
	back modal
	// quit marks the question q asks over unsaved edits, which stays
	// answerable on the too-small screen.
	quit bool
}

// open selects the first safe option and returns the list ready to show.
func (c *choiceModal) open() *choiceModal {
	c.cursor = 0
	for i, o := range c.options {
		if !o.destructive {
			c.cursor = i
			break
		}
	}
	return c
}

// quitting is true for the question q asks over unsaved edits.
func (c *choiceModal) quitting() bool { return c.quit }

func (c *choiceModal) preferredWidth() int { return 64 }

// update moves with ↑↓ or j k and picks with enter; esc picks nothing.
func (c *choiceModal) update(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "up", "k":
		c.cursor = max(0, c.cursor-1)
	case "down", "j":
		c.cursor = min(len(c.options)-1, c.cursor+1)
	case "esc":
		m.modal = c.back
	case "enter":
		m.modal = c.back
		if run := c.options[c.cursor].run; run != nil {
			return run(m)
		}
	}
	return nil
}

// content draws the lines, then each option: the selected one on the
// selection fill, a destructive one with its consequence in warn.
func (c *choiceModal) content(m *Model, width, height int) (string, []string, []string) {
	var body []string
	for _, line := range c.lines {
		body = append(body, wrapStyled(line, width)...)
	}
	if len(body) > 0 {
		body = append(body, "")
	}
	for i, o := range c.options {
		selected := i == c.cursor
		gutter, style := "  ", lipglossPlain
		if selected {
			gutter, style = "› ", bold
		}
		spans := []span{sp(gutter, accent), sp(o.label, style)}
		if o.destructive && o.consequence != "" {
			spans = append(spans, plain(" — "), sp(o.consequence, warnStyle))
		}
		body = append(body, row(spans, width, selected))
		if o.description != "" {
			body = append(body, "  "+quiet.Render(clip(o.description, width-2)))
		}
	}
	return c.title, body, []string{hint("enter", "choose"), hint("↑↓", "move"), hint("esc", "cancel")}
}
