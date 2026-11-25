# 05: Contract and schema viewer

**What to build:** The full-contract view and schema browser so a developer can understand an operation without leaving the terminal.

**Blocked by:** 04

**Status:** done (03 Screens › 05 · Contract viewer, C1–C6, plus E9 entry hint, 2026-11-25)

- [x] Entry: enter in the focused preview pane, or "View contract" in the : menu; no dedicated letter key
- [x] Operation view: parameters (path/query/header), request body, responses, security, servers
- [x] Nested schema expand/collapse with depth indicators; required vs optional; enums; examples
- [x] Schemas list and single-schema view; jumping from a $ref to its schema and back (esc)
- [x] Unsupported constructs shown honestly as "not validated" with reason
- [x] Long content scroll state (position in the pane title)

**Design notes:** enter toggles ▸/▾; `Name →` marks a named schema, → opens it and esc returns with the row still selected. The : menu rows "View contract" and "Browse schemas" are drawn with 13 Overlays.
