# 04: Welcome and project setup

**What to build:** Everything a user sees before a project is open: a Welcome screen to import a spec, create an empty project or reopen a recent one, project creation, and each failure that stops a project from opening, explained with a cause and a way out.

**Design:** design.figcraft › 03 Screens › 03 (L1–L10).

**Blocked by:** 02 — Cockpit shell and key model

**Status:** ready-for-agent

- [ ] L1 Welcome has no header; choices are Import a spec (selected), Create an empty project, and recent projects; recent projects whose folder is gone are left out
- [ ] Recent projects are remembered per user outside any project and never committed
- [ ] L2 Create project: one name field prefilled from the folder; the project goes in the current folder; one line names the files written
- [ ] L3 an invalid name shows the reason on the field row and enter stays disabled until it passes
- [ ] L4 folder not writable and L5 project open in another window are Problems with cause, fix and choices; a crashed window's lock is cleared automatically, never by a key
- [ ] L6 an unfinished save that conflicts with a file offers Show differences (selected) or keep the file on disk, labelled with what it discards
- [ ] L7 newer project format and L8 broken reqscope.yaml (with the excerpt and the line to fix) are Problems
- [ ] L9 after creating, Endpoints opens with an empty state whose one action is import and a ✓ message
- [ ] L10 a recovered save opens Endpoints with a ✓ message and no blocking screen
- [ ] Tests cover each path from launch, including the lock held by another running window
