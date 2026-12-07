# 08 — Let sign-in replace login steps

**What to build:** Scenarios no longer need protected login steps; existing ones keep running and point to sign-in.

**Blocked by:** 02, 04

**Status:** open

- [ ] Scenario runs use the environment's sign-in like any request
- [ ] Scenarios with secretExtracts still run; the editor suggests setting up sign-in instead
- [ ] README and design describe sign-in, not login chaining, as the way to authenticate
