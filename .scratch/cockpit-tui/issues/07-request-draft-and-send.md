# 07: Request draft and send

**What to build:** Opening an endpoint gives a request draft built from the contract, showing exactly where it will go; the user edits fields inline or the body in $EDITOR, sends with s, and can cancel.

**Design:** design.figcraft › 03 Screens › 06 (R1–R9); 14 (N3).

**Blocked by:** 05 — Endpoints with saved requests under their endpoint

**Status:** ready-for-agent

- [ ] R1 RequestLine shows the method, the one fully resolved URL (matching the header) and the draft state, with the source on the second row; never a template beside a resolved URL
- [ ] Fields use FieldRow: 16-cell label column, contract defaults faint with (default) until edited, required empty fields highlighted, unresolved {{variables}} warn and name the environment, secrets masked with their reference visible
- [ ] R3 enter edits a field inline with a block caret; enter keeps, esc drops
- [ ] R4 enter adds optional rows; query and header rows use their own syntax
- [ ] R5 enter on the body row hands it to $EDITOR with a waiting state; R6 on return the change shows as a diff
- [ ] R7 s sends; progress and elapsed time show as a hint bar message; esc cancels; R8 shows the cancelled state
- [ ] R9 a 2xx JSON response appears in the response pane, with tab moving focus to it
- [ ] Hints are s send, enter edit field, tab response, esc back
- [ ] At 80×24 matches N3
- [ ] Tests edit, send against a local server, cancel and check the screen
