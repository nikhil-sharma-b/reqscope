# 10 — Choose auth per endpoint and saved request

**What to build:** Every endpoint and saved request inherits the environment's auth by default, and can choose **No auth** or another credential instead, like Postman's "Inherit auth from parent".

**Blocked by:** 09

**Status:** not started

**Design:** `design.figcraft` section 18 · Request auth, U6–U9

**Approach:** Three levels, each inheriting from the one above: environment → endpoint → saved request. On an unsaved request from the contract, the Auth row sets the choice for that endpoint, so every request to it follows. On a saved request, it sets the choice for that saved request only. Choices are stored in project files by API, method and path (endpoint) or in the saved request, with no values. A credential choice is stored by name, since credentials belong to environments.

- [ ] Enter on the request's **Auth** row opens a Choice: **Inherit from <environment> (<auth>)** first, then **No auth**, sign-in, and each credential
- [ ] On an unsaved request the choice applies to the endpoint; a note names the endpoint
- [ ] On a saved request the first option is **Inherit from <endpoint> (<auth>)**; the choice applies to that saved request only
- [ ] The Auth row says where its value comes from: inherited from <environment>, set for this endpoint, or set for this request
- [ ] Endpoints the contract marks public (`security: []`, or Postman `noauth`) start as **No auth**, and the row says so
- [ ] A chosen credential missing from the active environment blocks sending and offers **Add <name> to <environment>…** or **Inherit instead**
- [ ] Scenario steps use their saved request's or endpoint's choice
- [ ] The CLI sends with the same choices; `--env` decides which credential values are used
