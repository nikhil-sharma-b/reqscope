# 08: Responses, network failures and contract checks

**What to build:** Whatever comes back, or fails to, the response pane says what happened in plain words: every response kind, every network failure with its cause and next step, and the contract check result without implying more validation than was done.

**Design:** design.figcraft › 03 Screens › 06 (R9–R20); 14 (N4).

**Blocked by:** 07 — Request draft and send

**Status:** ready-for-agent

- [ ] The response pane title carries the state (sending, cancelled, no response, headers, line range)
- [ ] R9 contract checks pass; R10 204 no content; R11 3xx is reported with its location and never followed; R12 4xx documented error; R13 5xx with a contract mismatch naming the field, expected and actual
- [ ] R14 a large body is truncated with its size and the result reads ▲ partly checked, listing the unsupported rules
- [ ] R15 binary or non-JSON bodies are described rather than dumped; R16 the headers view
- [ ] R17–R20 timeout, DNS, connection refused and TLS error each show the plain cause, the next step and "Nothing reached the contract checks"
- [ ] Status badges are reverse video with glyph and code; no response is an outline
- [ ] At 80×24 matches N4
- [ ] Tests cover each response kind and network failure against local servers
