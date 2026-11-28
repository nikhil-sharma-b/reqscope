# 18: Run scenarios: approvals, progress and failures

**What to build:** Running a scenario shows each step's progress, stops safely on esc, explains a failure with expected versus actual, and offers to run again from the failed step or from the start.

**Design:** design.figcraft › 03 Screens › 11 (P10–P15 and scenario rules).

**Blocked by:** 17 — Scenario list, editor and check; 09 — Safety gates

**Status:** ready-for-agent

- [ ] P10 a protected login step is a blocking Notice with a Choice list, Cancel selected, never a single-letter key; the header shows the destination; approval lasts for this scenario and is asked again if the step changes
- [ ] P11 running shows each step's state; P15 esc stops after the current step and says what was not sent
- [ ] P12 passed summary
- [ ] P13 a failure shows expected vs actual and the later steps as skipped
- [ ] P14 Run again is a Choice list: from the failed step (selected) or all steps; running from the failed step reuses the values earlier steps passed
- [ ] Production confirmation still applies to each step that sends to production, using the 07 gates from ticket 09: a read step asks "Send this request to production?" confirmed with y only (G1); a write step (POST, PUT, PATCH, DELETE) needs the environment name typed exactly, with enter disabled until it matches and ✕ on a mismatch (G5/G6). Replace the old "Send to production?" y-for-everything prompt in `internal/tui/workflows.go`, ideally by reusing `confirmProduction`/`typedNameModal` from `internal/tui/gates.go`; esc stops the run and says what was not sent (P15)
- [ ] Tests run passing, failing and cancelled scenarios against a local server, including run again from the failed step
