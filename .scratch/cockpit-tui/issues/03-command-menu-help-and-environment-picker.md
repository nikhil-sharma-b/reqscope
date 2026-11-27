# 03: Command menu, keys help and environment picker

**What to build:** The three overlays a user reaches from anywhere: the command menu for every action that has no key, keys help for the current screen, and the environment picker that switches where requests go.

**Design:** design.figcraft › 03 Screens › 13 (O1–O5); 09 (V1, V12).

**Blocked by:** 02 — Cockpit shell and key model

**Status:** ready-for-agent

- [ ] Every overlay opens centred, takes focus, and esc closes it and returns focus to what opened it; only one overlay at a time
- [ ] Command menu (: or ctrl+p): typing filters; results are grouped (this screen first, then Go to, then Project); a command's key shows on the right when it has one; no results says so; esc clears the search, then closes
- [ ] Keys help (?): this screen's keys first, including what the hint bar left out, then the global keys; read-only
- [ ] Environment picker (e) from any screen: a Choice list with each base URL as meta, the current one selected and tagged, production marked ▲, and "Manage environments…" as the last row
- [ ] Choosing an environment updates the header chip and URL at once
- [ ] Tests open each overlay by key, filter the command menu, switch environment and check the header
