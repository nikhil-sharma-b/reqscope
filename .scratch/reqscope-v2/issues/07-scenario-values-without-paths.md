# 07 — Pass values between steps without paths or {{name}}

**What to build:** After a run, pick a value from a step's response and a later step's field to put it in; Reqscope suggests the obvious ones (id into {id}).

**Blocked by:** 06

**Status:** open

- [ ] Pick a value from the step's last response, shown as fields with values, instead of typing $.path
- [ ] Choose where it goes in a later step (path, query, header, body field) instead of editing {{name}} by hand
- [ ] Suggest matches: a later step's empty {petId} or petId field and an earlier response's id or petId
- [ ] Plain words throughout: "Use from step 1" rather than extract, binding or pointer
