# 06: Request draft, send and response

**What to build:** The request screen across the full lifecycle of one request, so the user always knows what will be sent, where, and what came back.

**Blocked by:** 04

**Status:** ready-for-agent

- [ ] Draft from contract: dim contract defaults, resolved destination line, unfilled parameters highlighted
- [ ] Editing a field (inline caret, Enter keeps, Esc drops); adding/removing rows; header vs query syntax
- [ ] Body handed to $EDITOR (waiting state) and returned (diff of change)
- [ ] Sending: progress, elapsed time, Ctrl+c cancels; cancelled state
- [ ] Responses: 2xx JSON, 2xx empty (204), 3xx redirect reported, 4xx, 5xx, large body (truncated with size), binary/non-JSON body, headers view
- [ ] Network failures: timeout, DNS, connection refused, TLS error — each with plain cause and next step
- [ ] Contract checks: all pass, mismatch (which field, expected vs actual), partially checked (unsupported rules listed)
- [ ] Unsaved request vs saved case header; save-as-case flow entry point
