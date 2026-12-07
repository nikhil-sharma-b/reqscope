# 03 — Keep the sign-in alive

**What to build:** Built-in rules renew the access token without the person thinking about it, each switchable per environment.

**Blocked by:** 02

**Status:** done

**Implementation:** `internal/project/signin.go` (`renew`, `applySignIn`) and the 401 retry in `send`; `make check` and `make test` passed.

- [x] Refresh before expiry: when the token expires within 30 s, refresh first
- [x] On 401: refresh, then send the same request again, once; History keeps only the final exchange and says the sign-in was renewed
- [x] If refresh fails or there is no refresh token: sign in again with the stored details, then send again
- [x] Refresh sends the refresh token as a JSON or form body field, or as a bearer header, to a path on the same base URL; a rotated refresh token replaces the old one
- [x] Each rule can be turned off; with all off, a 401 just comes back with a hint to sign in
- [x] A renewal that fails leaves the 401 response and says why in plain words
