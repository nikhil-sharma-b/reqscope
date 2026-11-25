# 06: Request draft, send and response

**What to build:** The request screen across the full lifecycle of one request, so the user always knows what will be sent, where, and what came back.

**Blocked by:** 04

**Status:** ready-for-agent (starting point: 03 Screens › R1)

- [ ] Draft from contract: RequestLine shows the one resolved URL (matches the header), contract defaults dim, unfilled parameters highlighted
- [ ] Editing a field (inline caret, enter keeps, esc drops); adding optional rows with enter; header vs query syntax
- [ ] Body handed to $EDITOR (enter on the body row; waiting state) and returned (diff of change)
- [ ] Sending: progress and elapsed time in the hint bar message; esc cancels; cancelled state
- [ ] Responses: 2xx JSON, 2xx empty (204), 3xx redirect reported, 4xx, 5xx, large body (truncated with size), binary/non-JSON body, headers view
- [ ] Network failures: timeout, DNS, connection refused, TLS error — each with plain cause and next step
- [ ] Contract checks: all pass, mismatch (which field, expected vs actual), partially checked (unsupported rules listed)
- [ ] Unsaved vs saved request in RequestLine; save from the : menu (named, listed under its endpoint)
- [ ] Hint bar: s send · enter edit field · tab response · esc back
