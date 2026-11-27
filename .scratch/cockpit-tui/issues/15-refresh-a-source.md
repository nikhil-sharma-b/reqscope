# 15: Refresh a source

**What to build:** Refreshing an imported source shows what changes before it applies, and keeping the current spec is always the safe default.

**Design:** design.figcraft › 03 Screens › 08 (I11, I12 and refresh rules).

**Blocked by:** 14 — Import a spec

**Status:** ready-for-agent

- [ ] Refresh on a source (: menu) skips I1 and runs approval, discovery and choice steps only as needed
- [ ] I11 lists added, removed and changed operations and what happens to saved inputs; Keep the current spec is selected; applying names its consequence when it removes operations
- [ ] In a failure, Cancel import reads Keep the current spec and nothing changes
- [ ] I12 success is a ✓ message on Endpoints
- [ ] Tests refresh a source with added, removed and changed operations
