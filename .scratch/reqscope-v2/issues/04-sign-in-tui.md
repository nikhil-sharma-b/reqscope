# 04 — Set up sign-in in the TUI

**What to build:** A guided, non-technical setup: pick the sign-in request, type your details, done.

**Blocked by:** 02, 03

**Status:** done

**Implementation:** `internal/tui/signin.go`; `make check` and `make test` passed.

- [x] Entry points: the environment's Sign-in row, "Sign in…" in the command search, and "Sign in…" on a 401 response
- [x] Pick the sign-in request from the contract; likely ones (login, sign-in, token, auth, session) come first
- [x] A form built from the request's body fields; password-like fields are masked; choose keychain or this session only
- [x] After signing in, the found tokens are confirmed in one screen; when none is found, pick it from the response fields (masked), never type a path
- [x] The refresh request is suggested from the contract (paths with refresh, or the token endpoint); the person confirms or picks another, or chooses "sign in again instead"
- [x] The request line says "signed in" when the request will carry the token; the environment shows signed in, expires in, or signed out
- [x] Sign-in menu: Sign in again, Sign out, Change details…, Renewal rules…, Remove sign-in… (Keep selected)
