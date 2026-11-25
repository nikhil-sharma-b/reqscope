# 07: Safety gates

**What to build:** Every point where Reqscope stops a request for safety, designed so the reason and the way forward are obvious and never surprising.

**Blocked by:** 06

**Status:** ready-for-agent (starting point: 03 Screens › G1)

- [ ] Origin not approved: blocking Notice naming the origin and who asked, where approval is stored; approve / cancel as a Choice list with the selection on cancel
- [ ] Missing variable and missing credential: which one, in which environment, a choice that opens the fix
- [ ] Production read: blocking Notice, confirm with y (never a second s); header and RequestLine both show production
- [ ] Production write (POST/PUT/PATCH/DELETE): type the environment name to send; wrong text state
- [ ] Response contained a registered secret: blocked from storage, explained
- [ ] Redirect to another origin: stopped, final destination shown, raw URL required
- [ ] Each gate's hint bar, header state (blocked/production) and esc behaviour specified
