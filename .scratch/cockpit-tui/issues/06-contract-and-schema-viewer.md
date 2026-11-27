# 06: Contract and schema viewer

**What to build:** A developer can read an operation's full contract and browse its schemas without leaving the terminal, always told honestly what Reqscope does not validate.

**Design:** design.figcraft › 03 Screens › 05 (C1–C6).

**Blocked by:** 05 — Endpoints with saved requests under their endpoint

**Status:** ready-for-agent

- [ ] Opens with enter in the focused preview pane, or View contract and Browse schemas in the : menu; no dedicated letter key
- [ ] C1 operation view: path, query and header parameters, request body, responses, security and servers
- [ ] C2 nested schemas expand and collapse with enter (▸/▾), with depth shown, required vs optional, enums and examples
- [ ] C4 schemas list and single-schema view; C5 `Name →` opens a named schema and esc returns with the row still selected
- [ ] C3 unsupported constructs read "not validated" with the reason
- [ ] C6 long content shows its position in the pane title
- [ ] Tests open the viewer, expand a schema, follow a $ref and return
