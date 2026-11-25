# 09: Environments and credentials

**What to build:** Choosing and managing environments, variables, protected credentials and access, including production classification. Environments are not a place; they open with e.

**Blocked by:** 07

**Status:** ready-for-agent

- [ ] Environment picker (e): Choice list with the base URL as meta, current selected, production marked; "Manage environments" opens the full screen
- [ ] Manage screen: list with in-use marker and classification; empty base URL warning
- [ ] Edit variables (add, rename, delete, duplicate-key error)
- [ ] Credentials: set secret (masked input), session-only vs keychain, bind to header/query and exact URL, keychain unavailable error
- [ ] Origin approvals and CLI access (moved out of the header): approve, revoke, with an explanation of scope
- [ ] New environment; change classification to production (confirm); delete as a Choice that names what is affected
- [ ] Switching is reflected in the header immediately
