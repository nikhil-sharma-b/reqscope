# 19: Theme check, copy audit and removing the old screens

**What to build:** The finished TUI is checked against the design as a whole: representative screens in every theme mode, copy that matches the design, and no code left from the old tabbed model.

**Design:** design.figcraft › 03 Screens › 15 (T1–T20 and theme and consistency rules).

**Blocked by:** All of 01–18

**Status:** ready-for-agent

- [ ] E1, R13, G1, H1 and I11 render correctly in the terminal palette (dark and light), a custom theme and NO_COLOR
- [ ] Copy matches the design rules: Reqscope in prose, ✕ for failure, {{name}} for values, █ the only caret, "saved request" never "case", hints name the action, every error says what happened and what to do next, approvals are Choice lists
- [ ] Real terminal screenshots of E1, R13, G1, H1 and I11 at 120×36 match their design frames cell for cell (layout, glyphs, words); colour and font differences from the user's terminal are expected, gaps in box or block glyphs are not
- [ ] No single-letter destructive action remains anywhere
- [ ] Code for the old tabs, the leader menu, h/l, z and the : menu stand-ins is removed
- [ ] The README describes the new places and keys
- [ ] The full test suite passes
