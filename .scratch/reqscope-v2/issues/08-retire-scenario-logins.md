# 08 — Let sign-in replace login steps

**What to build:** Scenarios no longer need protected login steps; existing ones keep running and point to sign-in.

**Blocked by:** 02, 04

**Status:** done

**Implementation:** login steps offer **Use sign-in instead…** (`internal/tui/scenario_steps.go`); README and PRODUCT.md describe sign-in; `design.figcraft` has a new section 17 · Sign-in (A1–A13) and section 11 shows the new step screens (P5, P6, P16–P20); `make check` and `make test` passed.

- [x] Scenario runs use the environment's sign-in like any request
- [x] Scenarios with secretExtracts still run; the editor suggests setting up sign-in instead
- [x] README and PRODUCT.md describe sign-in, not login chaining, as the way to authenticate
- [x] design.figcraft shows the sign-in and scenario step screens
