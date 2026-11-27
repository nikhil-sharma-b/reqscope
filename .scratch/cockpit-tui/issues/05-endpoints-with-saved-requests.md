# 05: Endpoints with saved requests under their endpoint

**What to build:** The Endpoints place in every state a developer meets while finding an operation, with saved requests listed directly under their endpoint. The Saved place and its : menu stand-in go away.

**Design:** design.figcraft › 03 Screens › 04 (E1–E9); 10 (S1, S2); 14 (N1, N2).

**Blocked by:** 02 — Cockpit shell and key model

**Status:** done

- [x] E1/E2 list with preview pane, grouped by tag or ungrouped when the spec has no tags; method is a bold coloured 7-cell column
- [x] S1 saved requests appear as rows under their endpoint with their last result (✓ time ago, ✕ failing checks, or not run); an endpoint with none shows nothing extra; S2 selecting one previews its summary
- [x] E3–E5 find (/) shows the match count in the pane title; typing a verb filters by method; no matches shows one recovery line and esc clears
- [x] E6 with no specs imported, the empty state's one action is import
- [x] E7 several sources are distinguishable; E8 deprecated operations are faint with a struck summary and still selectable, operations with diagnostics are marked, long paths truncate with … and the selection scrolls into view
- [x] E9 tab focuses the preview pane; hints are enter open request, / find, e environment, ? all keys
- [x] The Saved place and the Saved entry in the : menu are removed
- [x] At 80×24 matches N1–N2
- [x] Tests drive browsing, find and saved rows by keys and read the screen
