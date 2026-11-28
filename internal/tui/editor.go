package tui

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
)

type editorFinishedMsg struct {
	id   int
	text string
	err  error
}

// editorWait is an editor that opened its own window, such as code --wait:
// the app stays on screen until it closes, and esc stops waiting. key is
// the draft whose body it holds, if any.
type editorWait struct {
	id           int
	key, command string
	cancel       context.CancelFunc
}

// ownWindow is whether an editor command opens its own window and waits
// for it to close, so the terminal stays with the app. -w alone is not
// enough: nano and vim give it other meanings, so it counts only for
// editors known to open a window.
func ownWindow(command string) bool {
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return false
	}
	windowed := map[string]bool{"code": true, "code-insiders": true, "cursor": true, "windsurf": true, "subl": true, "zed": true, "mate": true}[filepath.Base(fields[0])]
	for _, f := range fields[1:] {
		if f == "--wait" || f == "--block" || f == "-w" && windowed {
			return true
		}
	}
	return false
}

// editorProcess creates scratch content only after Bubble Tea releases the
// terminal. Run owns cleanup, including when the editor fails to start.
type editorProcess struct {
	command        string
	body           string
	ext            string
	result         string
	ctx            context.Context
	stdin          io.Reader
	stdout, stderr io.Writer
}

func (p *editorProcess) SetStdin(r io.Reader)  { p.stdin = r }
func (p *editorProcess) SetStdout(w io.Writer) { p.stdout = w }
func (p *editorProcess) SetStderr(w io.Writer) { p.stderr = w }
func (p *editorProcess) Run() (err error) {
	dir, err := os.MkdirTemp("", "reqscope-editor-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	// The extension lets the editor pick syntax highlighting.
	path := filepath.Join(dir, "reqscope."+p.ext)
	if err = os.WriteFile(path, []byte(p.body), 0600); err != nil {
		return err
	}
	// The editor setting is a user-owned shell command; the scratch path is a
	// positional argument so neither its name nor body can become shell code.
	ctx := p.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", "exec "+p.command+` "$1"`, "reqscope-editor", path)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = p.stdin, p.stdout, p.stderr
	if err = cmd.Run(); err != nil {
		return err
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	p.result = string(content)
	return nil
}

func editorCommand() string {
	if editor := strings.TrimSpace(os.Getenv("VISUAL")); editor != "" {
		return editor
	}
	if editor := strings.TrimSpace(os.Getenv("EDITOR")); editor != "" {
		return editor
	}
	return "vi"
}

// openEditor hands the text to $VISUAL or $EDITOR and calls done with what
// was saved. A terminal editor takes the terminal; one with its own window
// runs beside the app, which waits for it on screen.
func (m *Model) openEditor(key, text, ext string, done func(text string, err error) tea.Cmd) tea.Cmd {
	p := &editorProcess{command: editorCommand(), body: text, ext: ext}
	m.editorSeq++
	id := m.editorSeq
	m.editorDone = done
	if ownWindow(p.command) {
		ctx, cancel := context.WithCancel(context.Background())
		p.ctx = ctx
		m.editorWait = &editorWait{id: id, key: key, command: p.command, cancel: cancel}
		return func() tea.Msg {
			err := p.Run()
			return editorFinishedMsg{id: id, text: p.result, err: err}
		}
	}
	return tea.Exec(p, func(err error) tea.Msg { return editorFinishedMsg{id: id, text: p.result, err: err} })
}

// editorFinished applies what an editor saved, unless it is one the person
// stopped waiting for.
func (m *Model) editorFinished(msg editorFinishedMsg) tea.Cmd {
	if msg.id != m.editorSeq {
		return nil
	}
	if m.editorWait != nil {
		m.editorWait.cancel()
		m.editorWait = nil
	}
	done := m.editorDone
	m.editorDone = nil
	if done == nil {
		return nil
	}
	return done(msg.text, msg.err)
}

// stopWaiting gives up on an editor in its own window; what it holds is
// dropped when it closes.
func (m *Model) stopWaiting() {
	w := m.editorWait
	w.cancel()
	m.editorWait, m.editorDone = nil, nil
	if w.key != "" {
		m.say("Stopped waiting; the body is unchanged")
	} else {
		m.say("Stopped waiting; nothing changed")
	}
}

// notSaved says why an edited document was not applied and holds the text
// until the person chooses: edit it again (selected), or discard it. Esc
// keeps the choice open, since closing would lose what was typed.
func notSaved(err error, again func(m *Model) tea.Cmd) *choiceModal {
	lines := []string{}
	for _, line := range wrap(sentence(err.Error()), 60) {
		lines = append(lines, badStyle.Render(line))
	}
	lines = append(lines, "", quiet.Render("Your text is kept until you choose."))
	c := &choiceModal{title: "Not saved", lines: lines, options: []choiceOption{
		{label: "Edit again", run: again},
		{label: "Discard your text", consequence: "your edits are lost", destructive: true,
			run: func(m *Model) tea.Cmd { m.say("Discarded; nothing changed"); return nil }},
	}}
	c.cancel = func(m *Model) tea.Cmd {
		m.modal = c
		m.say("Choose Edit again, or Discard your text to drop it")
		return nil
	}
	return c.open()
}

// editText edits a document and applies it. When applying fails, the error
// is shown with a way back into the editor that keeps what was typed.
func (m *Model) editText(text, ext string, apply func(m *Model, text string) (tea.Cmd, error)) tea.Cmd {
	var edit func(current string) tea.Cmd
	edit = func(current string) tea.Cmd {
		return m.openEditor("", current, ext, func(edited string, err error) tea.Cmd {
			switch {
			case err != nil:
				m.say("The editor closed with an error; nothing changed")
				return nil
			case edited == text:
				m.say("No changes")
				return nil
			}
			cmd, err := apply(m, edited)
			if err != nil {
				m.modal = notSaved(err, func(m *Model) tea.Cmd { return edit(edited) })
			}
			return cmd
		})
	}
	return edit(text)
}
