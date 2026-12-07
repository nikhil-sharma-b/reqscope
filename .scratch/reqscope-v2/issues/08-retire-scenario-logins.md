# 08 — Let sign-in replace login steps

**What to build:** Scenarios no longer need protected login steps; existing ones keep running and point to sign-in.

**Blocked by:** 02, 04

**Status:** done, except the design file

**Implementation:** login steps offer **Use sign-in instead…** (`internal/tui/scenario_steps.go`); README and PRODUCT.md describe sign-in; `make check` and `make test` passed. `design.figcraft` is not updated yet.

- [x] Scenario runs use the environment's sign-in like any request
- [x] Scenarios with secretExtracts still run; the editor suggests setting up sign-in instead
- [x] README and PRODUCT.md describe sign-in, not login chaining, as the way to authenticate
- [ ] design.figcraft shows the sign-in and scenario step screens
