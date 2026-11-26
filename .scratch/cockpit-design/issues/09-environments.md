# 09: Environments and credentials

**What to build:** Choosing and managing environments, variables, protected credentials and access, including production classification. Environments are not a place; they open with e.

**Blocked by:** 07

**Status:** done (03 Screens › 09 · Environments and credentials, V1–V12 and rules)

- [x] Environment picker (e): Choice list with the base URL as meta, current selected, production marked; "Manage environments" opens the full screen
- [x] Manage screen: list with in-use marker and classification; empty base URL warning
- [x] Edit variables (add, rename, delete, duplicate-key error)
- [x] Credentials: set secret (masked input), session-only vs keychain, bind to header/query and exact URL, keychain unavailable error
- [x] Origin approvals and CLI access (moved out of the header): approve, revoke, with an explanation of scope
- [x] New environment; change classification to production (confirm); delete as a Choice that names what is affected
- [x] Switching is reflected in the header immediately
