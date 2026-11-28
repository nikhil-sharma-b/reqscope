# 06: Request draft, send and response

**What to build:** The request screen across the full lifecycle of one request, so the user always knows what will be sent, where, and what came back.

**Blocked by:** 04

**Status:** done (03 Screens › 06 · Request draft, send and response, R1–R22, 2026-11-25)

- [x] Draft from contract: RequestLine shows the one resolved URL (matches the header), contract defaults dim, unfilled parameters highlighted
- [x] Editing a field (inline caret, enter keeps, esc drops); adding optional rows with enter; header vs query syntax
- [x] Body handed to $EDITOR (enter on the body row; waiting state) and returned (diff of change)
- [x] Sending: progress and elapsed time in the hint bar message; esc cancels; cancelled state
- [x] Responses: 2xx JSON, 2xx empty (204), 3xx redirect reported, 4xx, 5xx, large body (truncated with size), binary/non-JSON body, headers view
- [x] Network failures: timeout, DNS, connection refused, TLS error — each with plain cause and next step
- [x] Contract checks: all pass, mismatch (which field, expected vs actual), partially checked (unsupported rules listed)
- [x] Unsaved vs saved request in RequestLine; save from the : menu (named, listed under its endpoint)
- [x] Hint bar: s send · enter edit field · tab response · esc back

**Design notes:** the response pane title carries the state (sending, cancelled, no response, headers, line range). Redirects are reported, never followed. Every network failure shows cause, next step, and "Nothing reached the contract checks". Save naming happens in the RequestLine state slot; the : menu row "Save request" is drawn with 13 Overlays.
