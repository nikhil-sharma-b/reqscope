package project

import (
	"bytes"
	"encoding/json"
	"maps"
	"net/url"
	"slices"
	"strings"
)

func maskedRunValue(text string) bool {
	return strings.Contains(text, "[REDACTED]")
}

// reopenEvidence builds a draft from prepared inputs and the sanitized
// exchange. Credential references are captured before attachment; the
// current environment resolves and authorizes them again on send.
func (c *Credentials) reopenEvidence(p PreparedRequest, evidence Exchange, bodyTemplate string, used []localCredential) (RequestDraft, bool) {
	d := p.reopen
	omitted := false
	clean := func(text string) (string, bool) {
		text = c.Sanitize(text)
		if maskedRunValue(text) {
			omitted = true
			return "", false
		}
		return text, true
	}
	d.URL, _ = clean(d.URL)
	d.Module, _ = clean(d.Module)
	d.EndpointID, _ = clean(d.EndpointID)
	d.ContentType, _ = clean(d.ContentType)
	for name, value := range d.Path {
		_, nameOK := clean(name)
		if safe, ok := clean(value); nameOK && ok {
			d.Path[name] = safe
		} else {
			delete(d.Path, name)
		}
	}
	filter := func(fields []RequestField, in string) []RequestField {
		var out []RequestField
		for _, f := range fields {
			name, nameOK := clean(f.Name)
			value, valueOK := clean(f.Value)
			sensitive := sensitivePosition(name)
			for _, item := range used {
				sensitive = sensitive || item.In == in && strings.EqualFold(item.Field, name)
			}
			if !nameOK || !valueOK || sensitive && !opaqueCredentialReference(value) {
				omitted = true
				continue
			}
			out = append(out, RequestField{Name: name, Value: value})
		}
		return out
	}
	d.Headers = filter(d.Headers, "header")
	d.Query = filter(d.Query, "query")
	media := exchangeMediaType(p.request.Header.Get("Content-Type"))

	switch d.BodyType {
	case "form", "multipart":
		// Uploads are selected again; a run never reattaches a local file.
		d.ContentType, _, _ = strings.Cut(d.ContentType, ";")
		for _, field := range p.form {
			f := field.FormField
			safe := filter([]RequestField{{Name: f.Name, Value: f.Value}}, "body")
			if f.File != "" || len(safe) == 0 {
				omitted = true
				continue
			}
			f.Name, f.Value = safe[0].Name, safe[0].Value
			f.ContentType, _ = clean(f.ContentType)
			d.Form = append(d.Form, f)
		}
	default:
		if strings.HasPrefix(media, "multipart/") {
			d.ContentType = ""
			d.Headers = slices.DeleteFunc(d.Headers, func(f RequestField) bool { return strings.EqualFold(f.Name, "Content-Type") })
			return d, true
		}
		body := evidence.Body
		if refs := secretReference.FindAllString(bodyTemplate, -1); len(refs) > 0 && !evidence.Binary && !evidence.Truncated {
			var withheld bool
			body, withheld = c.sanitizeExchangeBody(bodyTemplate, media, false, used, true)
			omitted = omitted || withheld
			if media == "application/x-www-form-urlencoded" {
				for _, ref := range refs {
					body = strings.ReplaceAll(body, url.QueryEscape(ref), ref)
				}
			}
		}
		if safe, ok := clean(body); ok {
			d.Body, ok = reopenBody(safe)
			omitted = omitted || !ok
		}
		omitted = omitted || evidence.Binary || evidence.Truncated || evidence.BodyWithheld && evidence.RetainedBytes > 0
	}
	return d, omitted
}

// RequestQuery returns the query fields safe to show in History.
func (r Run) RequestQuery() []RequestField {
	if r.reopen == nil {
		return nil
	}
	fields := slices.Clone(r.reopen.Query)
	for i := range fields {
		fields[i].Value = secretReference.ReplaceAllString(fields[i].Value, "[REDACTED]")
	}
	return fields
}

func reopenBody(body string) (string, bool) {
	// Sanitized JSON can include adjacent closing braces, which the request
	// interpolator treats as variable syntax. Indent the structure first.
	var formatted bytes.Buffer
	if json.Indent(&formatted, []byte(body), "", "  ") == nil {
		body = formatted.String()
	}
	if _, err := interpolate(body, nil); err != nil {
		return "", false
	}
	return body, true
}

// ReopenDraft returns independent, editable inputs from a retained run.
// Older records have only the sanitized exchange, so use what remains.
func (r Run) ReopenDraft(root string) (RequestDraft, bool, error) {
	if r.Scenario != nil {
		return RequestDraft{}, false, Fail("invalid_input", "open an individual request from History")
	}
	if r.reopen != nil {
		return CloneDraft(*r.reopen), r.reopenOmitted, nil
	}
	x := r.Request
	u, err := url.Parse(x.Destination)
	if err != nil || x.Destination == "" || x.Method == "" {
		return RequestDraft{}, false, Fail("invalid_input", "this run has no request to reopen")
	}
	d := RequestDraft{Method: x.Method, URL: SanitizedDestination(x.Destination), BodyType: "raw"}
	if maskedRunValue(d.URL) || strings.Contains(d.URL, "%5BREDACTED%5D") {
		d.URL = ""
	}
	// Recover a relative path for an older run where its original base is
	// still known. An absolute destination stays subject to the send gates.
	if review, err := ReviewAccess(root, r.Environment); err == nil && u.IsAbs() {
		longest := 0
		for _, module := range slices.Sorted(maps.Keys(review.BaseURLs)) {
			base := strings.TrimRight(review.BaseURLs[module], "/")
			if strings.HasPrefix(d.URL, base+"/") && len(base) > longest {
				d.Module, longest = module, len(base)
			}
		}
		if longest > 0 {
			d.URL = d.URL[longest:]
		}
	}
	for _, name := range slices.Sorted(maps.Keys(x.Headers)) {
		for _, value := range x.Headers[name] {
			if !sensitivePosition(name) && !maskedRunValue(name) && !maskedRunValue(value) {
				d.Headers = append(d.Headers, RequestField{Name: name, Value: value})
			}
		}
	}
	if multipartExchange(x) {
		d.Headers = slices.DeleteFunc(d.Headers, func(f RequestField) bool { return strings.EqualFold(f.Name, "Content-Type") })
	} else if !x.Binary && !x.Truncated && !x.BodyWithheld && !maskedRunValue(x.Body) {
		d.Body, _ = reopenBody(x.Body)
	}
	return d, true, nil
}
