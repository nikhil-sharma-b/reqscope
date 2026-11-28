# 01: Foundations — terminal-derived colour, themes, glyphs and grid

**What to build:** A Foundations page in `design.figcraft` that defines how every Cockpit screen gets its look: colours resolved from the user's terminal by default, an overridable theme, the glyph set, and the character-cell grid all screens snap to.

**Blocked by:** None (can start immediately).

**Status:** done

- [x] Token table maps every Theme variable (bg, text, muted, faint, line, accent, onAccent, ok, warn, danger, info, selection) to an ANSI slot or SGR attribute (default fg/bg, 0–15, bold, dim, reverse)
- [x] States the default: the terminal's own palette, no truecolour assumed; 16-colour and 256-colour fallbacks shown side by side
- [x] Rule: no tinted surface fills; hierarchy comes from borders, bold, dim and colour on text; fills only for selection and status badges (reverse video)
- [x] Theme config spec: file location, format, per-token overrides, a `terminal` default, and a sample custom theme (the original lime Cockpit)
- [x] `NO_COLOR` and monochrome rendering shown: every state still readable without colour (glyph + word, never colour alone)
- [x] Swatch board renders the same screen strip in Terminal dark, Terminal light and the custom theme (Theme mode "Custom sample")
- [x] Contrast checked for text, muted and faint against bg in both terminal modes; faint used only for hints, never for content
- [x] Glyph set fixed: box drawing (rounded panes), status marks (✓ ✕ ● ○ – ▲), arrows, spinner frames; ASCII fallback for each
- [x] Cell grid documented: 1 cell = 8.4 × 20 px in the file; reference sizes 80×24, 120×36, 160×48; all spacing in whole cells
- [x] Type rules: one monospace (the user's terminal font), weights limited to regular/bold, dim for secondary
