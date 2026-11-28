# 11: Scenarios

**What to build:** Building, checking and running multi-step scenarios with clear progress and failure explanations.

**Blocked by:** 10

**Status:** done

- [x] List with last run result; empty state with one action
- [x] Editor: steps, variables passed between steps, reorder, add from a saved request
- [x] Check results (: menu): valid, invalid references, missing approvals
- [x] Approve protected logins step (reuses the 07 gate)
- [x] Running: per-step progress, esc cancels
- [x] Passed summary; failed step with expected vs actual, skipped steps; re-run all / from failed step as a Choice list

**Design notes:** Approving a protected login step (P10) is a blocking Notice with a Choice list, Cancel selected, never a single-letter key (changed in 15, 2026-11-26).
