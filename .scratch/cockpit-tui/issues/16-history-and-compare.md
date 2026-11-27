# 16: History and compare

**What to build:** The History place lists past runs, opens one with its sanitized request, response and contract result, compares two, and reopens a run as a new request.

**Design:** design.figcraft › 03 Screens › 12 (H1–H13 and history rules); 14 (N7).

**Blocked by:** 07 — Request draft and send

**Status:** ready-for-agent

- [ ] H1 runs as RunRows (status, method, path, environment, when), pinned runs above recent ones; H2 with no runs, one line pointing to Endpoints
- [ ] H3 a run shows its request and response with secrets hidden and the contract check result from when it ran; H4 a failed check
- [ ] H5 space marks a run (◆); with two marked, H6 enter compares body, status and headers and notes the fields the comparison rules ignore; H7 says when responses match
- [ ] H8 : actions are Reopen as request, Pin or Unpin, and Delete…; H9 delete names what is lost with Keep selected; H11 pinning moves the run to the top
- [ ] H10 reopen loads a draft on Endpoints; hidden values come from the current environment, never from the run
- [ ] H12 / finds by endpoint, status (404, 5xx) or environment; H13 nothing matches says so; esc clears
- [ ] At 80×24 matches N7
- [ ] Tests list, open, compare, pin, delete, reopen and find runs
