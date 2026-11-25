# 07: Safety gates

**What to build:** Every point where Reqscope stops a request for safety, designed so the reason and the way forward are obvious and never surprising.

**Blocked by:** 06

**Status:** done (03 Screens › 07 · Safety gates, G1–G8 and gate rules)

- [x] Origin not approved: blocking Notice naming the origin and who asked, where approval is stored; approve / cancel as a Choice list with the selection on cancel
- [x] Missing variable and missing credential: which one, in which environment, a choice that opens the fix
- [x] Production read: blocking Notice, confirm with y (never a second s); header and RequestLine both show production
- [x] Production write (POST/PUT/PATCH/DELETE): type the environment name to send; wrong text state
- [x] Response contained a registered secret: blocked from storage, explained
- [x] Redirect to another origin: stopped, final destination shown, raw URL required
- [x] Each gate's hint bar, header state (blocked/production) and esc behaviour specified
