---
topic: test-strategy
tier: draft
compiled_at: 2026-12-22T18:48:23Z
compiled_by: dewey-distill-auto
synthesis_model: gpt-6.2-sol
sources:
  - test-strategy-20261218T221007-jay-flowers
  - test-strategy-20261220T201726-jay-flowers
  - test-strategy-20261220T201727-jay-flowers
---

# test-strategy

## Test cost guards outside fetch wiring

Put cost-guard logic in a named, table-testable function, not an inline `FetchAll` closure [test-strategy-20261218T221007-jay-flowers].

In gh-hud, the `askedAbout` map and `slices.DeleteFunc` under `mu` deduplicate review asks across two concurrent `prSection` callbacks, preventing overlapping searches from reading the same PR twice [test-strategy-20261218T221007-jay-flowers]. The suite’s only `FetchAll`-level test is live-client-only, so no scripted test catches a double-read regression and `-race` never exercises the lock [test-strategy-20261218T221007-jay-flowers]. Extract the filter, table-test overlapping and disjoint results, and assert the scripted gh runner’s call count so a duplicate read fails the test [test-strategy-20261218T221007-jay-flowers].

## Commit a coverage strategy even when there is no spec

An issue-driven branch that intentionally skips `specs/` and `openspec/changes/` still needs a committed coverage-strategy note to satisfy Constitution Principle IV; it does not need a retroactive full spec [test-strategy-20261220T201726-jay-flowers, test-strategy-20261220T201727-jay-flowers]. Use a package doc header or `internal/<pkg>/coverage.md` to record concrete targets by layer: which refusal branches are table-driven at unit level, where integration tests use hub fakes, and what the CLI and macOS end-to-end tests cover [test-strategy-20261220T201726-jay-flowers]. Identify which CI gate enforces each layer and reference the committed note from the PR [test-strategy-20261220T201727-jay-flowers]. Neither strong test coverage nor PR-body or issue prose substitutes for the committed plan: reviewers need a durable baseline to hold later changes to the same files to the documented coverage targets [test-strategy-20261220T201727-jay-flowers].

gh-hud’s release-cut change (PR #553, branch `release-cut`) had an 8-row plan-failure table, a 6-row cut-refusal table with zero-dispatch assertions, a concurrency guard test, a real-socket wire round-trip, CLI exit-code tests, and a `GHHudChecks` state-machine test block [test-strategy-20261220T201727-jay-flowers]. It still fell short of Constitution Principle IV because the coverage matrix was not documented in a committed artifact [test-strategy-20261220T201727-jay-flowers]. The review-time fix was to document the existing matrix—unit tests for each refusal branch, the real-socket wire round-trip, CLI exit codes, and the UI state machine—along with the CI gate for each layer [test-strategy-20261220T201727-jay-flowers].
