# 01: Terminal theme and NO_COLOR

**What to build:** Every screen takes its colours from the user's terminal instead of fixed hex values, a personal theme file can override them, and the whole TUI stays readable with NO_COLOR. The current screens adopt it as they are, so the change is visible straight away.

**Design:** design.figcraft › 01 Foundations (tokens, theme config, NO_COLOR, glyphs, contrast); 03 Screens › 15 (T1–T20) for the four modes side by side.

**Blocked by:** None (can start immediately)

**Status:** ready-for-agent

- [ ] Each Theme token (bg, text, muted, faint, line, accent, onAccent, ok, warn, danger, info, selection) resolves to an ANSI slot or SGR attribute as tabled on 01 Foundations; the default is the terminal's own 16-colour palette and truecolour is never assumed
- [ ] A personal theme file in the user config directory (never in the project) selects `terminal` or a named theme with `base: terminal` and per-token overrides; unset tokens keep their slot; a missing file means the terminal palette
- [ ] A custom colour uses a 256-colour index only when the terminal reports 256-colour support; otherwise its slot is used
- [ ] A theme file that cannot be read falls back to the terminal palette and says which file and what is wrong, as a warn message
- [ ] With NO_COLOR set or TERM=dumb every colour SGR is dropped while bold, dim and reverse stay; every state reads from glyph plus word (✓ 200, ✕ 500, ▲ PRODUCTION)
- [ ] No tinted surface fills: the selection row, status badges and the production chip are the only fills, rendered as reverse video
- [ ] faint is used only for hints and key legends, never for content
- [ ] The glyph set (rounded box drawing, ✓ ✕ ● ○ – ▲ ◆ ▸ ▾ █, arrows, spinner frames) matches 01 Foundations, each with its ASCII fallback
- [ ] Tests render a screen in the terminal palette, a custom theme and NO_COLOR and check the styling each produces
