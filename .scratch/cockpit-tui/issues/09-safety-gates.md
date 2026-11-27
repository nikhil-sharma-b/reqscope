# 09: Safety gates

**What to build:** Every point where Reqscope stops a request for safety tells the user why and how to go on, and nothing is ever sent by surprise.

**Design:** design.figcraft › 03 Screens › 07 (G1–G8 and gate rules); 13 (O7).

**Blocked by:** 08 — Responses, network failures and contract checks

**Status:** ready-for-agent

- [ ] G2 origin not approved: a blocking Notice naming the origin, who asked and where approval is stored; Approve and send / Cancel as a Choice list with Cancel selected; approval is written for that environment only
- [ ] G3 missing variable and G4 missing credential name which one and in which environment, with a choice that opens the environment editor on that field; after saving the user presses s again
- [ ] G1 production read: a blocking Notice confirmed with y, never a second s
- [ ] G5/G6 production write (POST, PUT, PATCH, DELETE): type the environment name; enter is disabled until it matches exactly; a mismatch shows ✕ and keeps the text
- [ ] G7 a response containing a registered secret is masked and never written to History or a saved request, with the reason shown
- [ ] G8 a redirect to another origin is stopped with the full destination shown; the only way on is a new request with the raw URL
- [ ] The header shows blocked for G2–G4 and production for G1, G5, G6; RequestLine shows ▲ production whenever the destination is production
- [ ] esc backs out to the draft with nothing sent (G1–G6), or to the response (G7, G8)
- [ ] Tests drive each gate by keys and assert nothing was sent until confirmed
