# 05 — Sign-in from the CLI

**What to build:** CLI sends and scenario runs use the environment's sign-in and its renewal rules; the CLI can sign in again and sign out but cannot set up sign-in details.

**Blocked by:** 02, 03

**Status:** done

**Implementation:** `internal/cli/signin.go`; `make check` and `make test` passed.

- [x] `signin status|run|out --env NAME` report, renew and forget the sign-in, under the existing CLI grant
- [x] Session-only sign-ins are unavailable to the CLI and say so
- [x] Tests cover CLI sends with an attached token, renewal on 401 and denial without a grant
