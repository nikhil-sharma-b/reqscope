# 12: Manage environments and variables

**What to build:** Environments are managed on one full screen opened from the picker: create, edit variables, classify as production and delete, each with its consequence named. The Environments place and its : menu stand-in go away.

**Design:** design.figcraft › 03 Screens › 09 (V2–V4, V9–V11 and environment rules); 14 (N6).

**Blocked by:** 03 — Command menu, keys help and environment picker

**Status:** ready-for-agent

- [ ] V2 "Manage environments…" opens a single-column list with the in-use marker and classification; an empty base URL is a warning
- [ ] V3 edit variables: add, rename, delete; V4 a duplicate key is an inline error
- [ ] V9 new environment
- [ ] V10 classifying as production is a Choice with the safe option selected and the effect named
- [ ] V11 delete is a Choice that names what is affected, with Keep selected
- [ ] The Environments place and its : menu stand-in are removed
- [ ] At 80×24 matches N6
- [ ] Tests create, edit, classify and delete an environment by keys
