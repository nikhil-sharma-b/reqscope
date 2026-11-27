# 13: Credentials, origin approvals and CLI access

**What to build:** Protected credentials, approved origins and CLI access are managed from the environment screen, each with its scope explained and every risky step behind a Choice.

**Design:** design.figcraft › 03 Screens › 09 (V5–V8).

**Blocked by:** 12 — Manage environments and variables

**Status:** ready-for-agent

- [ ] V5 set a secret with masked input, bound to one header or query parameter and one exact origin and base path, kept in the system keychain or for this session only
- [ ] V6 when the system keychain is unavailable the session-only fallback is selected and the screen says nothing was saved and how to retry
- [ ] V7 origins and CLI access are listed with an explanation of their scope; approve from here
- [ ] V8 revoke is a Choice with the safe option selected and the effect named
- [ ] Tests set a session-only secret, simulate a keychain failure and revoke an origin
