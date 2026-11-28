# 14: Import a spec

**What to build:** Importing from a file, a raw OpenAPI URL or a Swagger UI page, one step per screen, with origin approval, discovery progress, a preview before anything is written, and each failure explained.

**Design:** design.figcraft › 03 Screens › 08 (I1–I10, F1–F5 and import rules); 14 (N5).

**Blocked by:** 04 — Welcome and project setup; 05 — Endpoints with saved requests under their endpoint; 09 — Safety gates

**Status:** done

**Implementation:** `a6aac93` — `make check` and `make test` passed. Import approvals use the existing project-local access store, and the importer retains its existing fetch limits.

- [x] Import from Welcome or the Endpoints empty state opens I1; the header stays hidden until a project exists
- [x] I1 one field takes a Swagger UI page, raw OpenAPI URL or file path; tab opens a file picker
- [x] I2/I3 user info, secret-looking query parameters (api_key, token, access_token, sig) and #fragments are rejected on the field row before anything is fetched; enter stays disabled until valid
- [x] I4 the first fetch from a new origin is the 09 gate; I6 an origin found mid-discovery stops the same way; the safe choice is selected
- [x] I5 the hint bar message counts visited resources; esc cancels back to I1 with the URL kept
- [x] I7 several documents: a Choice list; I8 none: candidates so far and the raw URL advice
- [x] I9 preview shows operation and schema counts, diagnostics and unsupported constructs; nothing is written until the user chooses import
- [x] I10 success is a ✓ message on Endpoints
- [x] F1–F5 limits exceeded, reference cycle, missing reference, spec too large and JavaScript-dependent Swagger UI use the Problem layout
- [x] At 80×24 matches N5
- [x] Tests import from a file and from local servers, including a rejected URL and a failure
