# 03: Launch and project setup

**What to build:** Every screen a user can see before a project is open: choosing what to do, creating a project, and the failure paths, so a first-time user can get started without reading docs.

**Blocked by:** 02

**Status:** done (revised for the simplified Cockpit, 2026-11-25)

- [x] L1 Welcome: no header; import a spec (selected) / create an empty project, recent projects as choices; missing folders are left out
- [x] L2 Create project: one field (name, prefilled from the folder); the folder is the current one; one line says which files are written
- [x] L3 Invalid name: reason on the field row; enter disabled until it passes
- [x] L4 Folder not writable and L5 open in another window, each a Problem with cause, fix and choices; a crashed window's lock is cleared automatically, never by a key
- [x] L6 Unfinished save conflicts with a file: show differences (selected) / keep the file on disk, labelled with what it discards
- [x] L7 Newer project format and L8 broken reqscope.yaml with the excerpt and the line to fix
- [x] L9 Project created: Endpoints with an empty state whose one action is import; ✓ message in the hint bar
- [x] L10 Recovered save: no blocking screen; Endpoints opens with a ✓ message
