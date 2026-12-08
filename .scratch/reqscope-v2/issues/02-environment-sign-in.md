# 02 — Sign in per environment

**What to build:** An environment can sign in once and every request to its API then carries the access token, with no Authorization header in saved requests and no login step in scenarios.

**Blocked by:** reqscope-v1 06 — Use credentials without exposing them

**Status:** done

**Implementation:** `internal/project/signin.go`; `make check` and `make test` passed.

**Approach:** `signIn` in the environment file says which request signs in, where the tokens are in its response and how to send the access token. Sign-in details (the request body) and tokens live in OS credential storage, or in memory when session-only, keyed from local access state. Values are bound to the base URL they were signed in at: a changed base URL never receives them.

- [x] `environments/<id>.yaml` holds `signIn`: module, sign-in method/path/content type, token locations, header and prefix; no values
- [x] Sign-in details and tokens are kept in the system keychain, or for the session only; never in project files, History or output
- [x] Signing in sends the stored details to the module's base URL, reads the access token, refresh token and expiry (expires_in or the JWT exp), and stores them
- [x] Every request whose destination is under the signed-in base URL gets the access token in its header, unless the request sets that header itself
- [x] Token, refresh token and secret detail values are redacted everywhere; the sign-in response never leaves the project package
- [x] Sign-out forgets the tokens; removing sign-in also forgets the details
- [x] A changed base URL stops tokens and details being sent until the person signs in again in the TUI
- [x] Token fields are found without typing paths: common names (access_token, accessToken, token, refresh_token, expires_in …) are detected, nested one or two levels deep
