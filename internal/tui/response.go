package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

// shownBodyBytes is how much of a body the response pane lays out. Bigger
// bodies are cut on a line boundary and say so.
const shownBodyBytes = 256 << 10

var shownSize = strconv.Itoa(shownBodyBytes>>10) + " kB"

// responseBody is a response body as the pane shows it: the lines to scroll
// through, or a description when the body is not worth reading as text.
type responseBody struct {
	lines []string
	// about describes a body that is not shown, in place of its lines.
	about []string
	// cut is set when only the start of the lines is kept for display.
	cut bool
}

func describeBody(ex project.Exchange) responseBody {
	media := mediaType(ex.Headers)
	switch {
	case ex.BodyWithheld:
		return responseBody{about: []string{warnStyle.Render("Body withheld: it held authentication data that could not be safely redacted.")}}
	case ex.Binary:
		return responseBody{about: []string{"Binary body, not shown."}}
	case ex.Body == "":
		return responseBody{}
	case media == "text/html" || media == "application/xhtml+xml":
		about := []string{"HTML page, not shown."}
		if title := htmlTitle.FindStringSubmatch(ex.Body); title != nil {
			about = append(about, quiet.Render("Its title is “"+strings.Join(strings.Fields(title[1]), " ")+"”."))
		}
		return responseBody{about: about}
	}
	text := ex.Body
	var out bytes.Buffer
	if json.Indent(&out, []byte(text), "", "  ") == nil {
		text = out.String()
	}
	text = strings.TrimRight(text, "\n")
	b := responseBody{}
	if len(text) > shownBodyBytes {
		end := strings.LastIndexByte(text[:shownBodyBytes], '\n')
		if end <= 0 {
			end = shownBodyBytes
		}
		text, b.cut = text[:end], true
	}
	b.lines = strings.Split(text, "\n")
	if b.cut {
		b.lines = append(b.lines, "…")
	}
	return b
}

var htmlTitle = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

func mediaType(h map[string][]string) string {
	return strings.ToLower(strings.TrimSpace(strings.SplitN(headerValue(h, "Content-Type"), ";", 2)[0]))
}

// responseState follows the response pane's title: what is going on, or
// which lines of a long body show.
func (m *Model) responseState(d *draft, scroll scrollInfo) string {
	switch {
	case d.sending:
		return " · sending"
	case d.cancelled > 0:
		return " · cancelled"
	case d.exchange == nil:
		return ""
	case d.exchange.Status == 0:
		return " · no response"
	case d.headers:
		return " · headers"
	case scroll.scrolls():
		last := min(scroll.total, scroll.offset+scroll.height)
		return fmt.Sprintf(" · %s–%s of %s lines", thousands(scroll.offset+1), thousands(last), thousands(scroll.total))
	}
	return ""
}

func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// duration reads as the design writes it: 182 ms, 1.9 s.
func duration(ms int64) string {
	if ms < 1000 {
		return fmt.Sprintf("%d ms", ms)
	}
	return strings.TrimSuffix(strconv.FormatFloat(float64(ms)/1000, 'f', 1, 64), ".0") + " s"
}

// noResponseBadge is the outline that stands where a status would be.
func noResponseBadge() string {
	return quiet.Render("[– no response]")
}

func (m *Model) activeEnvName() string {
	if e, ok := m.envByID(m.data.activeEnv); ok {
		return e.Name
	}
	return "the environment"
}

// responseLines is the response pane as it fits, and the scroll position of
// its body for the frame.
func (m *Model) responseLines(d *draft, width, height int) ([]string, scrollInfo) {
	lines := []string{""}
	envName := ""
	if e, ok := m.envByID(m.data.activeEnv); ok {
		envName = e.Name
	}
	switch {
	case m.editorWait != nil && m.editorWait.key == d.key:
		return append(lines, "Waiting for your editor.", quiet.Render("Save and close the file to come back."), "", quiet.Render("Esc stops waiting and keeps the old body.")), scrollInfo{}
	case d.sending:
		method, _ := m.caseRoute(d.request)
		return append(lines, clip("Sending "+method+" "+m.filledPath(d)+" to "+envName+"…", width), "", quiet.Render("Esc cancels. Nothing is retried.")), scrollInfo{}
	case d.cancelled > 0:
		return append(lines, fmt.Sprintf("Cancelled after %.1f s. No response was received.", d.cancelled.Seconds()), "",
			quiet.Render("The server may still have handled it."), "Press "+m.keyName(actSend)+" to send again."), scrollInfo{}
	case d.naming != nil:
		return append(lines, m.namingNote(d)...), scrollInfo{}
	case m.gateNote(d) != "":
		return append(lines, quiet.Render(clip(m.gateNote(d), width))), scrollInfo{}
	case d.exchange == nil && m.busy != nil:
		return append(lines, quiet.Render("Preparing the request…")), scrollInfo{}
	case d.exchange == nil:
		if missing := m.requiredMissing(d); len(missing) > 0 {
			return append(lines, warnStyle.Render(clip("Fill "+listNames(missing)+" to send.", width))), scrollInfo{}
		}
		if envName == "" {
			return append(lines, "Press "+m.keyName(actSend)+" to choose where to send it."), scrollInfo{}
		}
		return append(lines, "Press "+m.keyName(actSend)+" to send to "+envName+"."), scrollInfo{}
	case d.exchange.Status == 0:
		return m.failureLines(d, width), scrollInfo{}
	}
	ex := d.exchange
	location := ""
	if ex.Status >= 300 && ex.Status < 400 {
		location = headerValue(ex.Headers, "Location")
	}
	meta := duration(ex.DurationMS) + " · "
	switch {
	case location != "":
		meta += "not followed"
	case ex.SecretInResponse != nil:
		meta += humanBytes(ex.RetainedBytes) + " · not stored"
	case ex.Body == "" && !ex.Binary && !ex.BodyWithheld:
		meta += "empty body"
	default:
		meta += humanBytes(ex.RetainedBytes)
		if ex.Truncated {
			meta += "+"
		}
		if media := mediaType(ex.Headers); media != "" {
			meta += " · " + media
		}
	}
	badge := statusBadge(ex.Status, statusText(ex.Status))
	head := append(lines, badge+"  "+quiet.Render(clip(meta, max(0, width-ansi.StringWidth(badge)-3))))
	if leak := ex.SecretInResponse; leak != nil {
		head = append(head, badStyle.Render(clip("✕ Kept out of History: it held the secret "+leak.Name+", masked here.", width)))
	}
	if d.find != nil {
		q := d.find.String()
		head = append(head, accent.Render("/ ")+d.find.view(width-20, d.finding)+"  "+quiet.Render(fmt.Sprintf("%d line%s", d.findHits(q), plural(d.findHits(q), "", "s"))))
	}
	if ex.CaseID != "" && !ex.Draft {
		head = append(head, quiet.Render("Sent as saved"))
	} else if ex.CaseID != "" {
		head = append(head, warnStyle.Render("Sent with unsaved edits"))
	}
	switch {
	case d.headers:
	case d.view.cut && ex.Truncated:
		head = append(head, warnStyle.Render(clip("Showing the first "+shownSize+" of the "+humanBytes(ex.RetainedBytes)+" kept.", width)))
	case d.view.cut:
		head = append(head, quiet.Render(clip("Showing the first "+shownSize+" of "+humanBytes(ex.RetainedBytes)+".", width)))
	case ex.Truncated:
		head = append(head, warnStyle.Render(clip("Only the first "+humanBytes(ex.RetainedBytes)+" was kept.", width)))
	}
	head = append(head, "")
	var body, foot []string
	switch {
	case d.headers:
		for _, name := range sortedKeys(ex.Headers) {
			for _, v := range ex.Headers[name] {
				body = append(body, clip(pad(strings.ToLower(name), fieldLabel)+" "+v, width))
			}
		}
		body = append(body, "", quiet.Render(sentence(m.keyName(actHeaders))+" shows the body again."))
	case location != "":
		body = append(body, clip(pad("Location", fieldLabel)+" "+location, width), "")
		for _, l := range wrap("Reqscope never follows redirects, so the request only went to "+m.activeEnvName()+".", width) {
			body = append(body, quiet.Render(l))
		}
		next := "If the move is permanent, update the " + m.activeEnvName() + " URL in Environments."
		if ex.Status != 301 && ex.Status != 308 {
			next = "The move is temporary. Send to the new location yourself if you expect it."
		}
		body = append(body, "", bold.Render("Next step"))
		body = append(body, wrap(next, width)...)
	case d.view.about != nil:
		head = append(head, d.view.about...)
	case len(d.view.lines) == 0:
		if c := ex.Contract; c != nil && hasCheck(c, "no body", "passed") {
			head = append(head, quiet.Render(fmt.Sprintf("No body, as the contract expects for %d.", ex.Status)))
		} else {
			head = append(head, quiet.Render("Empty body"))
		}
	default:
		body = d.view.lines
		if d.find != nil {
			q := strings.ToLower(d.find.String())
			var hits []string
			for _, line := range body {
				if q == "" || strings.Contains(strings.ToLower(line), q) {
					hits = append(hits, line)
				}
			}
			body = hits
		}
	}
	if !d.headers {
		foot = m.contractLines(d, width)
	}
	// The contract result stays in view; a long one gives way to the body
	// before the body disappears, keeping its heading and verdict.
	if len(foot) > 2 && height-len(head)-len(foot)-1 < 3 {
		foot = foot[:2]
	}
	room := max(1, height-len(head))
	if len(foot) > 0 {
		room = max(1, room-len(foot)-1)
	}
	d.scroll = max(0, min(d.scroll, len(body)-room))
	out := head
	for i := d.scroll; i < len(body) && i < d.scroll+room; i++ {
		out = append(out, clip(jsonLine(body[i]), width))
	}
	if len(foot) > 0 {
		// A body that fits has the contract right under it; a longer one
		// scrolls above the contract, which keeps the bottom of the pane.
		if len(body) > room {
			for len(out) < height-len(foot) {
				out = append(out, "")
			}
		} else if out[len(out)-1] != "" {
			out = append(out, "")
		}
		out = append(out, foot...)
	}
	return out, scrollInfo{d.scroll, room, len(body)}
}

func hasCheck(c *project.ContractResult, name, outcome string) bool {
	for _, check := range c.Checks {
		if check.Name == name && check.Outcome == outcome {
			return true
		}
	}
	return false
}

// failureLines say why nothing came back and what to try, and that the
// contract was never consulted.
func (m *Model) failureLines(d *draft, width int) []string {
	env := m.activeEnvName()
	title, why, next := "No response", "The request failed before a response came back.", "Check the "+env+" URL and your network, then send again."
	if d.sendErr != "" {
		why = d.sendErr
	}
	if f := d.exchange.Failure; f != nil {
		host := f.Host
		switch f.Kind {
		case "timeout":
			title = "Timed out after " + duration(f.TimeoutMS)
			why = env + " sent nothing back in time."
			next = "Check the service is healthy, or raise timeoutMs in the request JSON (" + m.keyName(actEditRaw) + ")."
		case "dns":
			title = "Could not find " + host
			why = "The name does not resolve on this network (DNS)."
			next = "Check the " + env + " URL for typos, or connect to the VPN if " + env + " is internal."
		case "refused":
			title = "Connection refused"
			why = "Nothing is listening at " + host + "."
			next = "Check the service is running and the port in the " + env + " URL is right."
		case "closed":
			title = "Connection closed"
			why = host + " closed the connection before answering."
			next = "Check the service logs: it may have stopped or rejected the request."
		case "tls":
			next = "Fix the certificate on the server, or check the " + env + " URL."
			switch f.Detail {
			case "self-signed":
				title, why = "TLS certificate not trusted", "The certificate for "+host+" is self-signed."
				next = "Add your company CA to the system trust store, or fix the certificate on the server."
			case "untrusted":
				title, why = "TLS certificate not trusted", "The certificate for "+host+" is signed by an authority this system does not trust."
				next = "Add your company CA to the system trust store, or fix the certificate on the server."
			case "expired":
				title, why = "TLS certificate expired", "The certificate for "+host+" has expired."
			case "wrong-host":
				title, why = "TLS certificate is for another host", "The certificate does not name "+host+"."
			case "not-tls":
				title, why = "No TLS at "+host, host+" answered, but not over TLS."
				next = "Use http:// in the " + env + " URL if the service has no TLS."
			default:
				title, why = "TLS handshake failed", "The secure connection to "+host+" could not be set up."
			}
		}
	}
	lines := []string{"", noResponseBadge(), "", bold.Render(clip(title, width))}
	lines = append(lines, wrap(why, width)...)
	lines = append(lines, "", bold.Render("Next step"))
	lines = append(lines, wrap(next, width)...)
	return append(lines, "", quiet.Render("Nothing reached the contract checks."))
}

// failureFlash is the hint bar message for a request that got no response.
func failureFlash(f *project.TransportFailure) string {
	if f == nil {
		return ""
	}
	return map[string]string{"timeout": "Timed out", "dns": "DNS lookup failed", "refused": "Connection refused", "tls": "TLS error", "closed": "Connection closed"}[f.Kind]
}

// contractLines are the contract result under the body: one summary line,
// then each mismatch or rule that was not validated.
// contractLines is the Contract section under a response: its heading, the
// verdict with a glyph that reads without colour, then each mismatch as
// FieldRows.
func (m *Model) contractLines(d *draft, width int) []string {
	ex := d.exchange
	c := ex.Contract
	out := []string{section("Contract")}
	switch {
	case c == nil && d.request.EndpointID == "":
		out = append(out, quiet.Render(clip("No contract for this request, so nothing was checked.", width)))
	case c == nil:
		out = append(out, quiet.Render(clip("Not checked: the contract was not available.", width)))
	default:
		glyph, style, text, detail := m.contractSummary(d, c)
		verdict := style.Bold(true).Render(glyph + " " + text)
		if room := width - ansi.StringWidth(verdict); ansi.StringWidth(" — "+detail) <= room {
			out = append(out, verdict+quiet.Render(" — "+detail))
		} else {
			out = append(out, verdict, quiet.Render(clip("— "+detail, width)))
		}
		names := m.schemaNamer(d, c)
		row := func(name, value string, style lipglossStyle) string {
			return quiet.Render(pad(name, fieldLabel)+" ") + style.Render(clip(value, max(1, width-fieldLabel-1)))
		}
		shown := 0
	mismatches:
		for _, check := range c.Checks {
			for _, x := range check.Mismatches {
				if check.Name == "status" {
					continue
				}
				if shown == 2 {
					out = append(out, quiet.Render(fmt.Sprintf("+%d more", c.Mismatches()-shown)))
					break mismatches
				}
				expected := x.Expected
				if owner := names(x.Field, true); owner != "" {
					expected += " (" + owner + ")"
				}
				out = append(out, row("field", x.Field, lipglossPlain), row("expected", expected, lipglossPlain), row("actual", x.Actual, badStyle))
				shown++
			}
		}
		if len(c.NotValidated) > 0 {
			out = append(out, warnStyle.Render("not validated"))
			var rules []string
			column := 0
			for _, g := range c.NotValidated[:min(4, len(c.NotValidated))] {
				rule, keyword, _ := strings.Cut(g.Rule, " ")
				if named := names(rule, false); named != "" {
					rule = named
				}
				if keyword != "" {
					rule += " " + keyword
				}
				rules = append(rules, rule)
				column = min(32, max(column, ansi.StringWidth(rule)))
			}
			for i, rule := range rules {
				out = append(out, clip(pad(clip(rule, column), column)+"  "+quiet.Render(c.NotValidated[i].Reason), width))
			}
			if more := len(c.NotValidated) - len(rules); more > 0 {
				out = append(out, quiet.Render(fmt.Sprintf("+%d more", more)))
			}
		}
	}
	for _, check := range ex.Checks {
		mark, style := "✓", okStyle
		switch check.Outcome {
		case "failed":
			mark, style = "✕", badStyle
		case "passed":
		default:
			mark, style = "•", quiet
		}
		text := "saved check " + check.Kind + " " + check.Outcome
		if check.Message != "" {
			text += "  " + check.Message
		}
		out = append(out, style.Render(mark+" ")+clip(text, width-2))
	}
	return out
}

// contractSummary is the one-line verdict: a glyph that reads without
// colour, what it means, and what it covered.
func (m *Model) contractSummary(d *draft, c *project.ContractResult) (string, lipglossStyle, string, string) {
	status := d.exchange.Status
	passed := 0
	var names []string
	noBody := hasCheck(c, "no body", "passed") || hasCheck(c, "no body", "failed")
	for _, check := range c.Checks {
		if check.Outcome == "passed" || check.Outcome == "partial" {
			passed++
		}
		name := check.Name
		switch {
		case name == "status" && noBody:
			name = "status " + strconv.Itoa(status)
		case name == "body":
			if n := m.namedSchema(d, check.Schema); n != "" {
				name += " " + n
			}
		}
		names = append(names, name)
	}
	switch {
	case !c.Documented:
		return "✕", badStyle, fmt.Sprintf("%d is not in the contract", status), "for this operation"
	case c.Failed() > 0:
		n := c.Mismatches()
		return "✕", badStyle, fmt.Sprintf("%d mismatch%s", n, plural(n, "", "es")), fmt.Sprintf("%d of %d checks pass", passed, len(c.Checks))
	case len(c.NotValidated) > 0:
		n := len(c.NotValidated)
		return "▲", warnStyle, "partly checked", fmt.Sprintf("%d check%s pass, %d rule%s not validated", passed, plural(passed, "", "s"), n, plural(n, "", "s"))
	}
	text := fmt.Sprintf("all %d check%s pass", len(c.Checks), plural(len(c.Checks), "", "s"))
	if status >= 300 {
		detail := fmt.Sprintf("%d is documented", status)
		if c.Description != "" {
			detail += ": " + c.Description
		}
		return "✓", okStyle, text, detail
	}
	return "✓", okStyle, text, strings.Join(names, ", ")
}

// namedSchema is the contract's name for a schema, when it has one.
func (m *Model) namedSchema(d *draft, s map[string]any) string {
	ep, ok := m.data.endpoints[d.request.EndpointID]
	if !ok || s == nil {
		return ""
	}
	spec := m.specByID(ep.SourceID)
	if spec == nil {
		return ""
	}
	return m.schemaIndex(spec).name(s)
}

// schemaNamer renames a body path from its nearest named schema, so
// body[].owner reads Pet.owner. With parent set, the path itself is not
// a candidate: it names where a field sits rather than what it is.
func (m *Model) schemaNamer(d *draft, c *project.ContractResult) func(path string, parent bool) string {
	var root map[string]any
	for _, check := range c.Checks {
		if check.Name == "body" {
			root = check.Schema
		}
	}
	return func(path string, parent bool) string {
		if root == nil || !strings.HasPrefix(path, "body") {
			return ""
		}
		steps := pathSteps(strings.TrimPrefix(path, "body"))
		limit := len(steps)
		if parent {
			limit--
		}
		best, at := "", -1
		s := root
		for i := 0; i <= limit && s != nil; i++ {
			if n := m.namedSchema(d, s); n != "" {
				best, at = n, i
			}
			if i == len(steps) {
				break
			}
			switch step := steps[i]; {
			case strings.HasPrefix(step, "["):
				s = object(s["items"])
			case step == ".*":
				s = object(s["additionalProperties"])
			default:
				s = object(object(s["properties"])[step[1:]])
			}
		}
		if at < 0 {
			return ""
		}
		return best + strings.Join(steps[at:], "")
	}
}

// pathSteps splits ".tags[0].name" into ".tags", "[0]", ".name".
func pathSteps(path string) []string {
	var steps []string
	for path != "" {
		end := strings.IndexAny(path[1:], ".[")
		if end < 0 {
			steps = append(steps, path)
			break
		}
		steps = append(steps, path[:end+1])
		path = path[end+1:]
	}
	return steps
}

// responseFlash is the hint bar message for a response: its status and
// time, or the one thing about it that matters most.
func responseFlash(ex project.Exchange, cut bool) (string, flashKind) {
	text := fmt.Sprintf("%d in %s", ex.Status, duration(ex.DurationMS))
	c := ex.Contract
	switch {
	case ex.SecretInResponse != nil:
		return fmt.Sprintf("%d · not stored: it held a secret", ex.Status), flashErr
	case ex.Status >= 300 && ex.Status < 400 && headerValue(ex.Headers, "Location") != "":
		return fmt.Sprintf("%d not followed", ex.Status), flashWarn
	case c != nil && c.Documented && c.Failed() > 0:
		n := c.Mismatches()
		return fmt.Sprintf("%d · %d contract mismatch%s", ex.Status, n, plural(n, "", "es")), flashErr
	case c != nil && !c.Documented:
		return fmt.Sprintf("%d · not in the contract", ex.Status), flashErr
	case ex.Status >= 500:
		return text, flashErr
	case ex.Status >= 400:
		return text, flashWarn
	case cut || ex.Truncated:
		return text + " · body truncated", flashOK
	}
	return text, flashOK
}
