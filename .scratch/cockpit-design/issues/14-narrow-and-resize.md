# 14: Narrow terminal and resize

**What to build:** How every place adapts below 120 columns, down to 80×24, and what happens when the terminal is too small.

**Blocked by:** 04, 05, 06, 07, 08, 09, 10, 11, 12

**Status:** ready-for-agent

- [ ] 80×24 versions of Endpoints, Request, Import, Environments, History, Scenarios: one pane at a time, the pane title names the other pane (tab)
- [ ] Header compaction: places shrink to their numbers, the URL truncates in the middle; the environment chip and production marker never drop
- [ ] Hint bar truncation: hints drop from the right, ? never drops; the message wins over hints
- [ ] Too-small terminal screen with minimum size
