# 09 — Credentials cover the whole API

**What to build:** A credential is sent with every request to its environment's API, the way sign-in already is. No path to type and no `{{secret:name}}` in each request. One credential set up once serves every endpoint.

**Blocked by:** reqscope-v1 06 — Use credentials without exposing them; 02

**Status:** done

**Implementation:** credentials cover their API's base URL and requests get the environment's auth as an opaque reference (`internal/project/auth.go`); the credential form drops the path field and the first auth becomes the default, later ones ask (`internal/tui/environments.go`, `internal/tui/signin.go`); **Auth for every request…**, the request's **Auth** row, and a confirm before a credential goes to a changed base URL (`Credentials.MoveToBase`, `internal/tui/request_auth.go`); README and PRODUCT.md updated; `make check` and `make test` passed.

**Design:** `design.figcraft` section 18 · Request auth, U1–U5

**Approach:** A credential is bound to its API's base URL and everything under it (the same `underBase` rule sign-in uses), not to one exact path. Each environment has one **auth for every request** per API: its sign-in, one of its credentials, or none. The first auth set up becomes that default without asking. A request whose destination is under the base URL gets the default auth, unless it chooses otherwise (10) or sets that header or query parameter itself.

- [x] The credential form has no path field; it says "Sent with every request to <base URL>"
- [x] A credential applies to every request under its API's base URL; a changed base URL stops it being sent until the person confirms, as with sign-in
- [x] `environments/<id>.yaml` holds the default auth per API under `auth` (`sign-in`, `secret:<name>`, or `none`); no values
- [x] The first sign-in or credential in an environment becomes its default; adding another asks, with **Keep <current>** selected
- [x] The environment screen shows **Auth for every request…** with the current choice; picking another takes effect at once
- [x] The request screen shows an **Auth** row with what will be sent and where it comes from (inherited from <environment>)
- [x] A request that sets the same header or query parameter itself (`{{secret:name}}`) keeps working and wins
- [x] Existing credentials bound to the base URL now cover the whole API; ones bound to a narrower path or one exact URL (such as a protected spec import) keep that scope
- [x] Existing environments with sign-in default to it; ones with exactly one credential default to that; otherwise none
- [x] Redirects outside the base URL still drop the credential before sending
- [x] README and PRODUCT.md describe credentials as covering the API
