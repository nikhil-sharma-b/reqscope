# 02: Shell and core components with focus model

**What to build:** A complete, documented component set that every screen is assembled from, plus a written focus and keyboard model, so any screen built later is consistent by construction.

**Blocked by:** 01

**Status:** done (revised for the simplified Cockpit, 2026-11-25)

- [x] Shell: Header (rows 1–2, hidden until a project is open), main slot, HintBar (last row); heights in cells
- [x] Header variants: no environment, nonproduction, production (filled chip, danger URL and rule), blocked (problem shown after the URL); status shows only when something blocks sending
- [x] Places: 1 Endpoints, 2 History, 3 Scenarios, each active state
- [x] Pane states: unfocused, focused, loading, empty, error, scrollable with position indicator; at most two panes per screen
- [x] Rows (ListRow, SavedRow, EnvRow, RunRow): default, selected, selected+unfocused pane, disabled/deprecated, marked (compare), long text truncation
- [x] Badges: Method (all verbs incl. HEAD/OPTIONS), Status (1xx–5xx, no response), EnvChip (each classification)
- [x] Notice tones info/warn/danger/ok; inline vs blocking; blocking confirms use a Choice list or a named key that differs from the key that opened it
- [x] FieldRow states: filled, contract default (dim), editing with caret, invalid, secret (masked), unresolved variable
- [x] Choice (selected, description, consequence, meta) and Problem (warn/danger, extra and choices slots, detail) for decisions and blocking failures
- [x] RequestLine: method, one resolved URL, draft state, source
- [x] Hint and HintBar: at most 4 hints, primary first in accent, danger hint for production; one message at a time
- [x] Keys and focus written: global keys only (↑↓ enter esc tab / 1–3 e s ? : q); esc always backs out of the innermost thing; no destructive action on a single letter
- [x] Every component lives on 02 Components with variants/properties, no detached copies in screens
