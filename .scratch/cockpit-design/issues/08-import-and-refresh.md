# 08: Import and refresh

**What to build:** Importing from a file, raw URL or Swagger UI page, and refreshing an existing source, with every intermediate and failure state.

**Blocked by:** 07

**Status:** ready-for-agent

- [ ] Entry: paste URL or choose file; input validation (user info, fragments, auth query params rejected with reason)
- [ ] Approve origin step (reuses the 07 gate), including a second origin discovered mid-import
- [ ] Discovering: progress with visited resources count; cancel
- [ ] Multiple specs found: choose one; none found: candidates so far and "use raw URL" advice
- [ ] Preview: operations/schemas counts, diagnostics, unsupported constructs
- [ ] Refresh diff: added / removed / changed operations; saved inputs retained notice
- [ ] Applied success; failures: limits exceeded, cycle, missing reference, oversized, JavaScript-dependent config
