# 08: Import and refresh

**What to build:** Importing from a file, raw URL or Swagger UI page, and refreshing an existing source, with every intermediate and failure state.

**Blocked by:** 07

**Status:** done (03 Screens › 08 · Import and refresh, I1–I12, F1–F5 and rules)

- [x] One step per screen, each with one primary action; no step strip to decode
- [x] Entry: paste URL or choose file; input validation (user info, fragments, auth query params rejected with reason) on the field row
- [x] Approve origin step (reuses the 07 gate), including a second origin discovered mid-import
- [x] Discovering: progress with visited resources count in the hint bar message; esc cancels
- [x] Multiple specs found: choose one (Choice list); none found: candidates so far and "use raw URL" advice
- [x] Preview: operations/schemas counts, diagnostics, unsupported constructs
- [x] Refresh diff: added / removed / changed operations; saved inputs retained notice
- [x] Applied success as a ✓ message; failures (limits exceeded, cycle, missing reference, oversized, JavaScript-dependent config) use the Problem layout
