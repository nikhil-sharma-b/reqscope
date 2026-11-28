package tui

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

// copyItem is one thing the Copy dialog offers: what it is called, the text
// it puts on the clipboard, and, when it cannot be copied now, why not and
// what to do instead.
type copyItem struct {
	label, text, why string
}

// openCopy opens the Copy dialog (y) for whatever has focus: an endpoint, a
// saved request, the request, its response or a History run. Secrets stay
// {{secret:name}} references in everything it copies.
func (m *Model) openCopy() tea.Cmd {
	switch m.context() {
	case "response":
		if d := m.req; d != nil {
			m.showCopy("Response", responseCopies(d))
		}
		return nil
	case "form":
		if d := m.req; d != nil {
			method, _ := m.caseRoute(d.request)
			return m.copyRequest(method+" "+m.filledPath(d), d.request, m.filledPath(d), true)
		}
	case "saved":
		if c, ok := m.selectedCase(); ok {
			_, route := m.caseRoute(c.Request)
			return m.copyRequest(c.Name, c.Request, route, true)
		}
	case "endpoints":
		if e, ok := m.selectedEndpoint(); ok && !m.schemas {
			d, _ := project.EndpointDraft(e.Endpoint)
			return m.copyRequest(e.Method+" "+e.Path, d, e.Path, false)
		}
	case "history":
		if r, ok := m.selectedRun(); ok {
			return m.copyRun(r)
		}
	}
	m.say("Select something to copy first")
	return nil
}

// showCopy opens the dialog: each item with a one-line preview of what it
// copies, the first one that can be copied selected.
func (m *Model) showCopy(subject string, items []copyItem) {
	c := &choiceModal{title: "Copy · " + subject, enterLabel: "copy"}
	for _, it := range items {
		it := it
		o := choiceOption{label: it.label, description: oneLine(it.text)}
		if it.why != "" {
			o.disabled, o.description = true, it.why
		} else {
			o.run = func(m *Model) tea.Cmd {
				m.ok("Copied " + it.label + " · " + oneLine(it.text))
				return tea.SetClipboard(it.text)
			}
		}
		c.options = append(c.options, o)
	}
	m.modal = c.open()
}

// copyRequest offers a request's URL, path and curl, and its JSON when
// withJSON is set. The URL needs the active environment to resolve, which
// happens off the interface thread; without one, only the path as written
// (and the JSON) can be copied.
func (m *Model) copyRequest(subject string, r project.RequestDraft, path string, withJSON bool) tea.Cmd {
	r = project.CloneDraft(r)
	var asJSON []copyItem
	if withJSON {
		b, _ := json.MarshalIndent(r, "", "  ")
		asJSON = []copyItem{{label: "Request as JSON", text: m.credentials.Sanitize(string(b))}}
	}
	if m.data.activeEnv == "" {
		m.showCopy(subject, append([]copyItem{
			{label: "URL", why: "Choose an environment with " + m.keyName(actEnvironment) + " to resolve it"},
			{label: "Path", text: path},
			{label: "As curl", why: "Needs an environment for its URL"},
		}, asJSON...))
		return nil
	}
	root, env, creds := m.root, m.data.activeEnv, m.credentials
	return m.waitFor("Preparing what to copy…", func() applyMsg {
		full, resolved, err := project.DraftDestination(root, env, r, creds)
		return func(m *Model) tea.Cmd {
			if err != nil {
				m.fail(err)
				return nil
			}
			e, _ := m.envByID(env)
			headers := make([]project.RequestField, len(r.Headers))
			for i, h := range r.Headers {
				headers[i] = project.RequestField{Name: h.Name, Value: m.expandVars(e, h.Value)}
			}
			method, _ := m.caseRoute(r)
			curl := curlCommand(method, full, headers, r.ContentType, r.BodyType, m.expandVars(e, r.Body), r.Form)
			m.showCopy(subject, append([]copyItem{
				{label: "URL", text: m.credentials.Sanitize(full)},
				{label: "Path", text: m.credentials.Sanitize(resolved)},
				{label: "As curl", text: m.credentials.Sanitize(curl)},
			}, asJSON...))
			return nil
		}
	})
}

// responseCopies are what a response offers: its body, its headers and its
// status line.
func responseCopies(d *draft) []copyItem {
	ex := d.exchange
	if ex == nil || ex.Status == 0 {
		return []copyItem{{label: "Body", why: "Nothing came back yet. Send the request first"}}
	}
	body := copyItem{label: "Body", text: ex.Body}
	switch {
	case ex.Binary || ex.BodyWithheld:
		body.why = "A binary body cannot be copied as text; copy the URL instead"
	case ex.Body == "":
		body.why = "The response has no body"
	}
	status := fmt.Sprintf("%d %s · %s", ex.Status, statusText(ex.Status), duration(ex.DurationMS))
	return []copyItem{body, {label: "Headers", text: headerText(ex.Headers)}, {label: "Status line", text: status}}
}

// copyRun offers a History run's response body, the URL it went to and the
// request as curl, as the run kept them: secrets were never stored.
func (m *Model) copyRun(r project.Run) tea.Cmd {
	root := m.root
	return m.waitFor("Reading the run…", func() applyMsg {
		full, err := project.GetRun(root, r.ID)
		return func(m *Model) tea.Cmd {
			if err != nil {
				m.fail(err)
				return nil
			}
			res, req := full.Response, full.Request
			body := copyItem{label: "Response body", text: res.Body}
			switch {
			case res.Binary || res.BodyWithheld:
				body.why = "A binary body was not kept as text"
			case res.Body == "":
				body.why = "No response body was kept"
			}
			var headers []project.RequestField
			for _, name := range sortedKeys(req.Headers) {
				for _, v := range req.Headers[name] {
					headers = append(headers, project.RequestField{Name: name, Value: v})
				}
			}
			curl := curlCommand(req.Method, req.Destination, headers, "", "raw", req.Body, nil)
			m.showCopy(m.runTitle(full)+" run", []copyItem{body,
				{label: "Request URL", text: m.credentials.Sanitize(req.Destination)},
				{label: "As curl", text: m.credentials.Sanitize(curl)}})
			return nil
		}
	})
}

// curlCommand writes a request as one curl command line, every value quoted
// for the shell.
func curlCommand(method, url string, headers []project.RequestField, contentType, bodyType, body string, form []project.FormField) string {
	parts := []string{"curl"}
	if method = strings.ToUpper(method); method != "" && method != "GET" {
		parts = append(parts, "-X", method)
	}
	parts = append(parts, shellQuote(url))
	typed := false
	for _, h := range headers {
		typed = typed || strings.EqualFold(h.Name, "Content-Type")
		parts = append(parts, "-H", shellQuote(h.Name+": "+h.Value))
	}
	switch bodyType {
	case "form":
		for _, f := range form {
			parts = append(parts, "--data-urlencode", shellQuote(f.Name+"="+f.Value))
		}
	case "multipart":
		for _, f := range form {
			if f.File != "" {
				parts = append(parts, "-F", shellQuote(f.Name+"=@"+f.File))
			} else {
				parts = append(parts, "-F", shellQuote(f.Name+"="+f.Value))
			}
		}
	default:
		if body == "" {
			break
		}
		if contentType == "" && bodyType == "json" {
			contentType = "application/json"
		}
		if contentType != "" && !typed {
			parts = append(parts, "-H", shellQuote("Content-Type: "+contentType))
		}
		parts = append(parts, "--data-raw", shellQuote(body))
	}
	return strings.Join(parts, " ")
}

// shellQuote wraps s in single quotes for a POSIX shell.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// headerText is headers one per line, names in lower case, sorted.
func headerText(h map[string][]string) string {
	var lines []string
	for name, values := range h {
		for _, v := range values {
			lines = append(lines, strings.ToLower(name)+": "+v)
		}
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// oneLine is text on a single line, for a preview.
func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}
