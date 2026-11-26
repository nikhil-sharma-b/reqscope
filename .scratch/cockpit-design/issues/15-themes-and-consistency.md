# 15: Theme samples and consistency pass

**What to build:** Proof that the full screen set holds up across themes, and a final pass for detail and consistency before implementation.

**Blocked by:** 01–14

**Status:** done (03 Screens › 15 · Themes and consistency, T1–T20 and rules, 2026-11-26)

- [x] Representative screens rendered in Terminal dark, Terminal light, Custom sample and NO_COLOR
- [x] Copy audit: every action names what it does, every error names cause and recovery, terminology consistent with PRODUCT.md
- [x] Every screen built from 02 Components (no detached overrides); naming and page organisation tidy
- [x] 00 Index lists each ticket and its frames, kept current

**Design notes:** NO_COLOR is a fourth Theme mode. History, Scenarios and the request panes now use RunRow, StepRow, ScenarioRow, FieldRow (new selected state), Status and Notice; Places use their real active variants. Scenario frames are P1–P15 so C1–C6 stays with 05.
