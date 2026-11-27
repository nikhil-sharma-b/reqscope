# 11: Edit checks and comparison rules

**What to build:** A saved request's checks and comparison rules can be edited in place, with invalid checks explained and the effect of ignored fields previewed.

**Design:** design.figcraft › 03 Screens › 10 (S6–S8).

**Blocked by:** 10 — Save, run and manage saved requests

**Status:** ready-for-agent

- [ ] S6 checks list status, header and JSON path assertions on the saved request
- [ ] S7 an invalid check cannot be saved; the error says what is wrong and gives examples
- [ ] S8 comparison rules list ignored fields and preview their effect on the last two runs
- [ ] Edits follow the unsaved-edits rules from 10
- [ ] Tests add, break and fix a check and preview an ignored field
