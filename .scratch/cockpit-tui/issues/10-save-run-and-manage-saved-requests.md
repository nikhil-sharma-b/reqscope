# 10: Save, run and manage saved requests

**What to build:** A request can be saved under its endpoint, run again as saved, duplicated and deleted, and unsaved edits are never lost without the user choosing to.

**Design:** design.figcraft › 03 Screens › 06 (R21, R22); 10 (S3–S5, S9–S15).

**Blocked by:** 05 — Endpoints with saved requests under their endpoint; 08 — Responses, network failures and contract checks

**Status:** ready-for-agent

- [ ] R21/S3/S4 Save request in the request's : menu names it in the RequestLine state slot; R22 RequestLine then shows the saved name
- [ ] S5 names are unique per endpoint; a taken name is an inline error, never an overwrite
- [ ] S9 saved request actions live in the : menu
- [ ] S11 s on a saved request runs it as saved; the result lands on its row and in the hint bar
- [ ] S12 duplicate selects the copy under the same endpoint
- [ ] S10 delete is a Choice that names what is lost (including scenarios that use it), with Keep selected
- [ ] S13 unsaved edits show a ● unsaved marker on the row; S14 leaving and S15 quitting ask with a Choice list (save, discard labelled with what is lost, Keep editing/Keep working selected)
- [ ] Tests save, collide, run, duplicate, delete and leave with unsaved edits
