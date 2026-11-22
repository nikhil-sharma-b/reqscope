# 07: Safety gates

**What to build:** Every point where Reqscope stops a request for safety, designed so the reason and the way forward are obvious and never surprising.

**Blocked by:** 06

**Status:** ready-for-agent

- [ ] Origin not approved: what origin, who asked, approve / cancel, where approval is stored
- [ ] Missing variable and missing credential: which one, in which environment, jump to fix
- [ ] Production read: confirm with second press; strip and request line both show production
- [ ] Production write (POST/PUT/PATCH/DELETE): type the environment name to send; wrong text state
- [ ] Response contained a registered secret: blocked from storage, explained
- [ ] Redirect to another origin: stopped, final destination shown, raw URL required
- [ ] Each gate's hint bar, strip state and Esc behaviour specified
