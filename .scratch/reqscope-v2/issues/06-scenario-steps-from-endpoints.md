# 06 — Add any endpoint as a scenario step

**What to build:** A scenario step can be any endpoint, filled from the contract, without saving a request first.

**Blocked by:** 02

**Status:** done

**Implementation:** steps take `name` and `request` instead of `caseId` (`internal/project/scenarios.go`); picker, step menu and step requests in `internal/tui/scenario_steps.go`; `make check` and `make test` passed.

- [x] The step picker lists endpoints with their saved requests beneath; picking an endpoint adds a step with its own request
- [x] A step's request opens in the request screen; changes save into the scenario
- [x] Steps that use a saved request keep working
