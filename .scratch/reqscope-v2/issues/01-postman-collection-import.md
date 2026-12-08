# 01 — Import Postman collections

**What to build:** Import a Postman collection from a local file or a raw URL, so a team whose API lives in Postman gets the same endpoint list, request drafts and refresh as an OpenAPI import.

**Blocked by:** reqscope-v1 02 — Import and inspect local API specifications; reqscope-v1 07 — Import from Swagger UI and specification URLs

**Status:** done

**Implementation:** `internal/project/postman.go`; `make check` and `make test` passed.

**Approach:** Detect a Postman collection by its `info.schema` and convert it to an OpenAPI 3.1 document inside the existing import path. Endpoint IDs, preview, digest review, refresh and the TUI import flow are reused unchanged. The source records `format: postman-2.1` (or `postman-2.0`) and shows as "Postman Collection v2.1".

- [x] Both interfaces import Postman Collection v2.0 and v2.1 JSON from a file or a raw URL; content decides the format, no new flags
- [x] Collection v1 and unknown schemas fail with an export-as-v2.1 hint
- [x] Requests become operations: `:name` and `{{name}}` path segments become path parameters, query and header entries become parameters, folders become tags
- [x] Raw (JSON, XML, text), urlencoded, form-data (with files), GraphQL and binary bodies become request bodies with examples
- [x] Saved example responses become responses with examples; requests without one get a `default` response
- [x] Collection, folder and request auth (bearer, basic, API key, no auth) become security schemes; other auth types are reported
- [x] Credential values (auth, credential headers and query entries, secret variables, credential-named body fields, cookies) are replaced with `[REDACTED]` before anything is stored; scripts are kept without their code
- [x] Diagnostics name skipped scripts, duplicate method/path requests, unsupported methods and auth, and the variables to define in an environment
- [x] Refresh re-reads the collection and keeps endpoint IDs; contract editing refuses Postman sources with a clear message
- [x] Tests cover conversion, redaction, digest review, refresh, raw URL discovery, v1 rejection and the TUI preview label
