# 05: Contract and schema viewer

**What to build:** The full-contract view and schema browser so a developer can understand an operation without leaving the terminal.

**Blocked by:** 04

**Status:** ready-for-agent

- [ ] Entry: enter in the focused preview pane, or "View contract" in the : menu; no dedicated letter key
- [ ] Operation view: parameters (path/query/header), request body, responses, security, servers
- [ ] Nested schema expand/collapse with depth indicators; required vs optional; enums; examples
- [ ] Schemas list and single-schema view; jumping from a $ref to its schema and back (esc)
- [ ] Unsupported constructs shown honestly as "not validated" with reason
- [ ] Long content scroll state (position in the pane title)
