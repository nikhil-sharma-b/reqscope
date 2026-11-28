# 02: Cockpit shell and key model

**What to build:** The TUI is reorganised into the Cockpit shell: a two-row header once a project is open, three places (1 Endpoints, 2 History, 3 Scenarios), at most two panes with one focus, and a hint bar with at most four hints and one message. The key model shrinks to the global keys, and every screen keeps working from 120×36 down to 80×24. Existing screens move into the shell unchanged in content; Saved requests and Environments stay reachable from the : menu until 05 and 12 give them their new homes.

**Design:** design.figcraft › 02 Components (Shell, Header, Places, Pane, HintBar, Choice, Keys and focus); 03 Screens › 13 (O6, O8–O13); 14 (N1–N4, N9–N11).

**Blocked by:** 01 — Terminal theme and NO_COLOR

**Status:** done

- [x] Header (rows 1–2) is hidden until a project is open; it shows the project, the three places with the current one active, and where a request will go: environment chip and resolved base URL; production fills the chip and turns the URL and the rule under the header danger; the blocked state shows the problem after the URL
- [x] Places are 1 Endpoints, 2 History, 3 Scenarios; Saved requests and Environments are no longer places
- [x] Panes: rounded borders, exactly one focused (accent border, bold accent title), tab switches focus, and the focused pane's title names the other (tab › Preview); scrollable panes show first–last of total and a track
- [x] Hint bar: at most 4 hints for what has focus, primary first in accent, danger hint for production; ? never drops; one message on the right with tone glyph; ok, info and warn clear after 4 s or on the next action, danger stays until the next key, progress stays until done or esc; a newer message replaces the older
- [x] Global keys only: ↑↓ and j k, enter, esc, tab, /, 1–3, e, s, ?, : and ctrl+p, q; h/l pane focus, z zoom, the Space (leader) menu and numbered menu shortcuts are gone
- [x] esc backs out of the innermost thing (a send in flight, a field being edited, a find, an overlay, the second pane) and never quits; closing anything returns focus to what opened it
- [x] Choice list component: ↑↓ moves, enter picks, the safe option is selected, a destructive option is never selected first and shows its consequence in warn; no option sits on a single letter (the quit question uses it; the other confirmations move to it in 09)
- [x] q quits at once with nothing unsaved; with unsaved edits it lists what would be lost in a Choice list with Keep working selected
- [x] Below 120 columns each place shows one pane at a time and tab switches panes; the header compacts in order (drop "sends to", places shrink to numbers except the current one, URL truncates in the middle) and never drops the environment chip or production marker; hints drop from the right and a message wins over hints
- [x] Below 80×24 the too-small screen shows the current and minimum size with q quit; resizing back restores the screen exactly, focus and edits included; nothing is sent or cancelled by a resize
- [x] keys.yaml still rebinds the global keys; an existing file with a leader entry still loads and a message says the leader is no longer used
- [x] Tests drive places, focus, esc, messages, quit and resize by keys and read the screen
