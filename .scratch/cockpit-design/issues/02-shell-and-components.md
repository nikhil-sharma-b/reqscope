# 02: Shell and core components with focus model

**What to build:** A complete, documented component set that every screen is assembled from, plus a written focus and keyboard model, so any screen built later is consistent by construction.

**Blocked by:** 01

**Status:** done

- [x] Shell anatomy annotated: destination strip, section tabs, top area, main panes, hint bar; heights in cells
- [x] DestinationStrip variants: nonproduction, production, no environment, origin not approved, credential missing, sending in progress
- [x] SectionTabs: all five active states plus none; counts; overflow when names don't fit
- [x] Pane states: unfocused, focused, zoomed, loading, empty, error, scrollable with position indicator
- [x] Rows (ListRow, EnvRow, RunRow, NavItem): default, selected, selected+unfocused pane, disabled/deprecated, marked (compare), long text truncation
- [x] Badges: Method (all verbs incl. HEAD/OPTIONS), Status (1xx–5xx, no response), EnvChip (each classification)
- [x] Notice tones info/warn/danger/ok, each with title + recovery line; inline vs blocking usage rules
- [x] FieldRow states: filled, contract default (dim), editing with caret, invalid, secret (masked), unresolved variable
- [x] Hint bar rules: max keys shown, ordering, message area priority (error > progress > info), transient vs sticky messages
- [x] Focus model written: what h/l/j/k/Tab/Esc/z do in every pane combination; Esc ladder; one focused element at all times
- [x] Every component lives on 01 Components with variants/properties, no detached copies in screens
