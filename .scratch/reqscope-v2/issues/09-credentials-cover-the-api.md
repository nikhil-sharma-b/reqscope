# 09 — Credentials cover the whole API

**What to build:** A credential is sent with every request to its environment's API, the way sign-in already is. No path to type and no `{{secret:name}}` in each request. One credential set up once serves every endpoint.

**Blocked by:** reqscope-v1 06 — Use credentials without exposing them; 02

**Status:** not started

**Design:** `design.figcraft` section 18 · Request auth, U1–U5

**Approach:** A credential is bound to its API's base URL and everything under it (the same `underBase` rule sign-in uses), not to one exact path. Each environment has one **auth for every request** per API: its sign-in, one of its credentials, or none. The first auth set up becomes that default without asking. A request whose destination is under the base URL gets the default auth, unless it chooses otherwise (10) or sets that header or query parameter itself.

- [ ] The credential form has no path field; it says "Sent with every request to <base URL>"
- [ ] A credential applies to every request under its API's base URL; a changed base URL stops it being sent until the person confirms, as with sign-in
- [ ] `environments/<id>.yaml` holds the default auth per API (`signIn`, a credential name, or `none`); no values
- [ ] The first sign-in or credential in an environment becomes its default; adding another asks, with **Keep <current>** selected
- [ ] The environment screen shows **Auth for every request…** with the current choice; picking another takes effect at once
- [ ] The request screen shows an **Auth** row with what will be sent and where it comes from (inherited from <environment>)
- [ ] A request that sets the same header or query parameter itself (`{{secret:name}}`) keeps working and wins
- [ ] Existing credentials bound to the base URL now cover the whole API; ones bound to a narrower path or one exact URL (such as a protected spec import) keep that scope
- [ ] Existing environments with sign-in default to it; ones with exactly one credential default to that; otherwise none
- [ ] Redirects outside the base URL still drop the credential before sending
- [ ] README and PRODUCT.md describe credentials as covering the API
