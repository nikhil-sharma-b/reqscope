# 10 — Choose auth per endpoint and saved request

**What to build:** Every endpoint and saved request inherits the environment's auth by default, and can choose **No auth** or another credential instead, like Postman's "Inherit auth from parent".

**Blocked by:** 09

**Status:** done

**Implementation:** endpoint choices in `reqscope.yaml` under `endpointAuth` (with `inherit` for public endpoints), saved-request choices as `auth` in the case file, resolved by `project.AuthFor` and applied on every send, scenario step and CLI run; the Auth Choice and the gates for a missing credential or sign-in in `internal/tui/request_auth.go`; reopened History runs keep the choice; `make check` and `make test` passed.

**Design:** `design.figcraft` section 18 · Request auth, U6–U9

**Approach:** Three levels, each inheriting from the one above: environment → endpoint → saved request. On an unsaved request from the contract, the Auth row sets the choice for that endpoint, so every request to it follows. On a saved request, it sets the choice for that saved request only. Choices are stored in project files by API, method and path (endpoint) or in the saved request, with no values. A credential choice is stored by name, since credentials belong to environments.

- [x] Enter on the request's **Auth** row opens a Choice: **Inherit from <environment> (<auth>)** first, then **No auth**, sign-in, and each credential
- [x] On an unsaved request the choice applies to the endpoint; a note names the endpoint
- [x] On a saved request the first option is **Inherit from <endpoint> (<auth>)**; the choice applies to that saved request only
- [x] The Auth row says where its value comes from: inherited from <environment>, set for this endpoint, or set for this request
- [x] Endpoints the contract marks public (`security: []`, or Postman `noauth`) start as **No auth**, and the row says so
- [x] A chosen credential missing from the active environment blocks sending and offers **Add <name> to <environment>…** or **Inherit instead**
- [x] Scenario steps use their saved request's or endpoint's choice
- [x] The CLI sends with the same choices; `--env` decides which credential values are used
