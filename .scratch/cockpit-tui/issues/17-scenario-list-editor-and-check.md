# 17: Scenario list, editor and check

**What to build:** The Scenarios place lists scenarios with their last result, and scenarios are built in the TUI from saved requests: add and reorder steps, pass values between them, and check what blocks running.

**Design:** design.figcraft › 03 Screens › 11 (P1–P9 and scenario rules); 14 (N8).

**Blocked by:** 10 — Save, run and manage saved requests

**Status:** done

- [x] P1 ScenarioRows show step count and last run result; P2 with none, one action: New scenario
- [x] P3 the editor lists steps as StepRows and shows who sets and who uses each value
- [x] P5 steps are saved requests only, added from a picker grouped by endpoint
- [x] P4 alt ↑↓ reorders; the moved row shows whether its values still resolve
- [x] P6 a step passes a value by name from its response; later steps write {{name}}
- [x] P7 scenario actions live in the : menu; delete is a Choice with Keep selected
- [x] P8 Check says ready to run; P9 lists what blocks running: values used before they are set, protected logins not approved
- [x] At 80×24 matches N8
- [x] Tests build a two-step scenario by keys, reorder it, and check it
