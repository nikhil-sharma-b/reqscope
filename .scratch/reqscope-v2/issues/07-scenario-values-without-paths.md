# 07 — Pass values between steps without paths or {{name}}

**What to build:** After a run, pick a value from a step's response and a later step's field to put it in; Reqscope suggests the obvious ones (id into {id}).

**Blocked by:** 06

**Status:** done

**Implementation:** `internal/tui/scenario_values.go` (values from the last run or the contract example, fields of a later step, suggestions); `make check` and `make test` passed.

- [x] Pick a value from the step's last response, shown as fields with values, instead of typing $.path
- [x] Choose where it goes in a later step (path, query, header, body field) instead of editing {{name}} by hand
- [x] Suggest matches: a later step's empty {petId} or petId field and an earlier response's id or petId
- [x] Plain words throughout: "Use from step 1" rather than extract, binding or pointer
