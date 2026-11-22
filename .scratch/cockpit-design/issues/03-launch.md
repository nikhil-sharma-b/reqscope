# 03: Launch and project setup

**What to build:** Every screen a user can see before a project is open: choosing what to do, creating a project, and the failure paths, so a first-time user can get started without reading docs.

**Blocked by:** 02

**Status:** ready-for-agent

- [ ] No project found: import a spec / start empty / open another folder, with recent projects
- [ ] Create project form: folder, name; Tab/Enter movement; defaults shown; preview of files that will be written
- [ ] Validation: empty name, invalid characters, folder already contains a project, path does not exist
- [ ] Folder not writable and lock held by another process, each with cause and fix
- [ ] Interrupted write recovered on open (journal replay) and conflict that blocks reopening, naming the file to reconcile
- [ ] Unsupported or malformed reqscope.yaml with diagnostic line
- [ ] Success hand-off: lands on Endpoints with an empty state that points to import
