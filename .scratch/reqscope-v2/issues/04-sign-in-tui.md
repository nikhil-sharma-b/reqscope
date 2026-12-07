# 04 — Set up sign-in in the TUI

**What to build:** A guided, non-technical setup: pick the sign-in request, type your details, done.

**Blocked by:** 02, 03

**Status:** open

- [ ] Entry points: the environment's Sign-in row, "Sign in…" in the command search, and "Sign in…" on a 401 response
- [ ] Pick the sign-in request from the contract; likely ones (login, sign-in, token, auth, session) come first
- [ ] A form built from the request's body fields; password-like fields are masked; choose keychain or this session only
- [ ] After signing in, the found tokens are confirmed in one screen; when none is found, pick it from the response fields (masked), never type a path
- [ ] The refresh request is suggested from the contract (paths with refresh, or the token endpoint); the person confirms or picks another, or chooses "sign in again instead"
- [ ] The request screen shows the header that sign-in adds; the environment shows signed in, expires in, or signed out
- [ ] Sign-in menu: Sign in again, Sign out, Change details…, Renewal rules…, Remove sign-in… (Keep selected)
