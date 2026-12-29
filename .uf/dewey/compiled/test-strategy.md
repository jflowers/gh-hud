---
topic: test-strategy
tier: draft
compiled_at: 2026-12-29T15:57:34Z
compiled_by: dewey-distill-auto
synthesis_model: gpt-6.2-sol
sources:
  - test-strategy-20261218T221007-jay-flowers
  - test-strategy-20261220T201726-jay-flowers
  - test-strategy-20261220T201727-jay-flowers
  - coverage-strategy-20261221T135437-jay-flowers
  - coverage-strategy-20261223T200815-jay-flowers
  - mac-ui-testing-20261223T181928-jay-flowers
  - regression-testing-20261222T202637-jay-flowers
  - test-coverage-20261220T201729-jay-flowers
  - test-coverage-20261220T204221-jay-flowers
  - test-coverage-20261220T215034-jay-flowers
  - test-coverage-20261220T235337-jay-flowers
  - test-coverage-20261222T214701-jay-flowers
  - test-coverage-20261223T212551-jay-flowers
  - test-strategy-20261220T235244-jay-flowers
  - test-strategy-20261221T135440-jay-flowers
---

# test-strategy

## Test cost guards outside fetch wiring

Put cost-guard logic in a named, table-testable function, not an inline `FetchAll` closure [test-strategy-20261218T221007-jay-flowers].

In gh-hud, the `askedAbout` map and `slices.DeleteFunc` under `mu` deduplicate review asks across two concurrent `prSection` callbacks, preventing overlapping searches from reading the same PR twice [test-strategy-20261218T221007-jay-flowers]. The suite’s only `FetchAll`-level test is live-client-only, so no scripted test catches a double-read regression and `-race` never exercises the lock [test-strategy-20261218T221007-jay-flowers]. Extract the filter, table-test overlapping and disjoint results, and assert the scripted gh runner’s call count so a duplicate read fails the test [test-strategy-20261218T221007-jay-flowers].

## Commit a coverage strategy even when there is no spec

An issue-driven branch that intentionally skips `specs/` and `openspec/changes/` still needs a committed coverage-strategy note to satisfy Constitution Principle IV; it does not need a retroactive full spec [test-strategy-20261220T201726-jay-flowers, test-strategy-20261220T201727-jay-flowers]. Use a package doc header or `internal/<pkg>/coverage.md` to record concrete targets by layer: which refusal branches are table-driven at unit level, where integration tests use hub fakes, and what the CLI and macOS end-to-end tests cover [test-strategy-20261220T201726-jay-flowers]. Identify which CI gate enforces each layer and reference the committed note from the PR [test-strategy-20261220T201727-jay-flowers]. Neither strong test coverage nor PR-body or issue prose substitutes for the committed plan: reviewers need a durable baseline to hold later changes to the same files to the documented coverage targets [test-strategy-20261220T201727-jay-flowers].

gh-hud’s release-cut change (PR #553, branch `release-cut`) had an 8-row plan-failure table, a 6-row cut-refusal table with zero-dispatch assertions, a concurrency guard test, a real-socket wire round-trip, CLI exit-code tests, and a `GHHudChecks` state-machine test block [test-strategy-20261220T201727-jay-flowers]. It still fell short of Constitution Principle IV because the coverage matrix was not documented in a committed artifact [test-strategy-20261220T201727-jay-flowers]. The review-time fix was to document the existing matrix—unit tests for each refusal branch, the real-socket wire round-trip, CLI exit codes, and the UI state machine—along with the CI gate for each layer [test-strategy-20261220T201727-jay-flowers].

Treat a branch outside `specs/NNN-*`, `opsx/*`, and `quick/*` as a cue to check whether spec routing was skipped: glob `specs/` and `openspec/changes/` against the branch and the diff’s touched paths, then verify whether the new code has a committed strategy [test-coverage-20261220T201729-jay-flowers]. New code without a strategy is a CRITICAL finding under the severity pack’s Tester row even when `go test -race -shuffle=on` is green [test-coverage-20261220T201729-jay-flowers]. One established pre-merge remedy is to put the strategy in the design under a retroactive `openspec/changes/<name>/`: record per-layer targets, map each scope bullet to named tests, and mark each uncovered branch as cover or accept [test-coverage-20261220T201729-jay-flowers, test-strategy-20261220T235244-jay-flowers]. Name the actual gates: `make ci` runs tidy, proto-check, lint, `go test -race -shuffle=on`, and vuln; `make mac-check` runs the Swift `GHHudChecks` harness [test-coverage-20261220T201729-jay-flowers].

PR #657 repeated the pattern: launch, reap, judge, and PR-verify had table-driven or end-to-end tests, but no committed matrix identified the unit and integration targets, existing tests, deferrals, and enforcing gate for each path [coverage-strategy-20261221T135437-jay-flowers, test-strategy-20261221T135440-jay-flowers]. The shared fixture in `lean_test.go` stubbed out the real `leanReady` auth refusals, and the 4h max-run SIGTERM branch went untested even though `reapLeanLocked` takes a `now time.Time` parameter [test-strategy-20261221T135440-jay-flowers]. CI printed `go tool cover -func` output without enforcing a threshold; add a threshold assertion on `coverage.out`, which the test job in `ci.yml` already produces, rather than adding new tooling [coverage-strategy-20261221T135437-jay-flowers, test-strategy-20261221T135440-jay-flowers].

For a Tier-2 feedback assessment, verify the missing artifact, count the hand-written changes against the wire-contract surface, and enumerate the concrete untested branches; that evidence supports ACCEPT rather than AUTHOR-DECIDES [test-strategy-20261220T235244-jay-flowers]. In PR #608, the inventory exposed held-7d and macOS-7d thresholds never exercised through `readPatchStates`, a first-read-failure Summary that displayed “up to date” for a machine that had never been read, and missing render checks in `internal/ui/fleet_test.go` and `rollout_test.go` [test-strategy-20261220T235244-jay-flowers].

## Audit the strategy against the diff and the named tests

Group changed production files by feature slice and require the strategy to cover each group with a layer target, requirement-to-test traceability, and an inventory of gaps [test-coverage-20261220T235337-jay-flowers]. In PR #553, `internal/releases/coverage.md` addressed the #549 cut slice but omitted the #550 `release_due` slice, including dispatch lifecycle, due rules, snooze persistence, macOS wiring, and the PR’s deepest test file, `release_due_test.go` [test-coverage-20261220T235337-jay-flowers]. If the inventory says gaps are filed as follow-ups, verify the actual issue numbers rather than treating a range such as #585–#596 as proof [test-coverage-20261220T235337-jay-flowers].

Derive the cover-or-accept inventory from the command-wiring diff, not just from model tests: walk client request construction, menu-to-parameter mappings, view-to-`CutTarget` construction, and `publish()` gating, and ask which check fails if a value is swapped or a request is miswired [test-coverage-20261220T215034-jay-flowers, test-coverage-20261220T235337-jay-flowers]. If no check fails, add a pin or an inventory row [test-coverage-20261220T215034-jay-flowers, test-coverage-20261220T235337-jay-flowers]. PR #553’s inventory missed the `HubConnection` methods `snoozeRelease`, `releasePlan`, and `cutRelease`, `PlanCommands.snooze`’s 1/7/0 day mapping, and the `PlanPane` and `ReleasesPane` target wiring; none was pinned by `GHHudChecks` [test-coverage-20261220T215034-jay-flowers].

Check that each named test exists and can reach the behavior the strategy claims it covers [coverage-strategy-20261223T200815-jay-flowers]. In PR #768, the plan credited nonexistent config format tests with covering a new TOML option and omitted the README-documented commit-count suffix on the rollout-done notice, which the default harness’s nil compare map made unreachable [coverage-strategy-20261223T200815-jay-flowers].

## Pin wiring at the surface where it can break

For a routing fix, assemble the real components as production does, fake only the execution seam, drive one meaningful transition, and assert the observable result [regression-testing-20261222T202637-jay-flowers]. In PR #710, `TestToolkitNotifyIsAnAlert` tested `hub.ToolkitNotify` in isolation, so reverting `buildToolkit`’s `Notify: notifyFn` wiring left the suite green; a composition test should use a fake command runner and check the event kind, alert type, and mute behavior [regression-testing-20261222T202637-jay-flowers]. Mentally revert the wiring line: if no test would fail, the regression is not pinned [regression-testing-20261222T202637-jay-flowers].

Give each surface named in an issue’s Tests section its own check in that platform’s checks target [test-coverage-20261220T204221-jay-flowers]. Issue #550 named the Cut Release… and Snooze controls separately, but PR #555’s `GHHudChecks` assertions on `row.release`, tag, why, and statuses did not pin either control’s command wiring [test-coverage-20261220T204221-jay-flowers]. A shared `CaseRow.release != nil` rendering condition cannot catch deletion of the `PlanPane` Snooze menu, swapped 1/7/0 day values in `PlanCommands.snooze`, or removal of `HubConnection.snoozeRelease`; the live checks already exercise comparable commands such as `unqueue`, `moveQueued`, and `enrollEpic` [test-coverage-20261220T204221-jay-flowers].

When a `hub.Dispatcher` method changes what `publish()` puts on the snapshot, make the fake return observably different data [test-coverage-20261222T214701-jay-flowers]. An identity `Shown` implementation on `fakeDisp` lets the call site disappear without a test failure; instead, have the fake drop a recognizable row and assert that both `h.Snapshot().Plan` and a subscriber’s snapshot exclude it, following `TestSnapshotCasesCarryDecisionActions` [test-coverage-20261222T214701-jay-flowers].

## Put decision predicates where the harness can reach them

In the macOS app, `GHHudChecks` constructs `Ghhud_V1_Snapshot` values directly, but `HubConnection.snapshot` is `public private(set)` and populated only by discovery, so checks cannot reach a predicate embedded in `PlanCommands` that reads the connection [mac-ui-testing-20261223T181928-jay-flowers]. In PR #764, that left both the stale-action guard against executing the wrong action by a stale index and `agentRow`’s ⌘D Start Agent gate uncovered, even though their `GHHudKit` ingredients were checked [mac-ui-testing-20261223T181928-jay-flowers]. Put pure snapshot predicates in static `GHHudKit` functions on `PlanList` or `CaseRow`, and let `PlanCommands` call them [mac-ui-testing-20261223T181928-jay-flowers].

For a refusal-retry fallback in an existing action loop, test both the actions the fallback can select and each guard condition independently [test-coverage-20261223T212551-jay-flowers]. In `fix/chore-merge-same-pass`, cover `mergeNow` and `mergeEnqueue` on their respective paths when `cleanRefusal` and `mergeReadyButState` gate a second `applyMerge` [test-coverage-20261223T212551-jay-flowers]. A not-ready case with both `CI=CIPending` and `ChecksRunning=1` stays green if either guard condition is deleted; use a `TestAutoMergeAction`-style table with one false condition per row, including separate rows for `ThreadsClear`, `CancelledChecks`, and `ReviewDecision` [test-coverage-20261223T212551-jay-flowers].
