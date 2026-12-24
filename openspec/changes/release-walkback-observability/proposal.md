## Why

When `main` has many consecutive failing commits, planning a
release walks back up to 30 commits one at a time, each costing
two or more GitHub API calls in sequence, which can exceed the
Go client's one-minute `ReleasePlan` deadline with no log output
to explain the apparent hang.

## What Changes

- **Measure the walk before fixing it**: add a reproducible
  timing harness that drives `walkBack` through a real or faked
  30-commit red run and reports per-commit and total wall time,
  API call count, and whether the 60s budget was exceeded.
- **Hub-side walk observability**: `Hub.ReleasePlan` and the
  `releases` walk log structured progress (walk start, each
  commit visited, CI result, elapsed) so a long planning call
  is visibly progressing rather than hung.
- **Deadline that fits the walk**: raise the Go client's
  `ReleasePlan` deadline from 60s to a value that comfortably
  covers a full 30-commit walk with secondary-rate-limit headroom
  (analysis in design chooses 2 minutes; Mac app already waits
  3 minutes, so the client remains the tighter bound).
- **Per-commit lookup batching**: reduce serial cost per walked
  commit by running independent lookups concurrently (check-runs
  page read, `actions/jobs` fan-out for cancelled macOS jobs) and
  bounding that concurrency, cutting the expected 60+ serial calls
  without changing release semantics.
- **Secondary-rate-limit resilience**: surface 429/secondary-limit
  responses as retryable with backoff rather than immediate
  deadline failures where the GitHub client allows it.

Not changing: the `maxWalk = 30` depth, the `GH_SHIP_DEPTH`
semantics, the CI gate itself (`ciCheck` / `requiredCheck` /
`unacquiredMacOS`), the tag and workflow checks, or the cut path
(`CutRelease` keeps its own 2-3 minute bounds).

## Capabilities

### New Capabilities

- `release-planning`: how a release target commit is chosen by
  walking back from `HEAD` to the newest green commit, how that
  walk is observed, how its latency and call budget are bounded,
  and how its deadline relates to the client.

### Modified Capabilities

None — `openspec/specs` has no prior `release-planning` or
`releases` capability; this change establishes the first.

### Removed Capabilities

None.

## Impact

- **Code**: `internal/releases/plan.go` (`walkBack`,
  `walkStop`, `ciCheck` call sites), `internal/releases/gate.go`
  (`checkRuns`, `unacquiredMacOS` concurrency), `internal/hub/
  release.go` (`ReleasePlan` logging wrapper),
  `internal/api/client.go` (`ReleasePlan` `withDeadline` value),
  `internal/api` rate-limit/retry handling if touched,
  `cmd/gh-hud/release.go` only if error surfacing changes.
- **Docs**: `CHANGELOG.md` Unreleased entry for the deadline
  and observability fix; no README behavior change beyond
  clarifying that a long walk now logs progress — that
  README/docs clarification rides the existing docs
  tracker (issue #823), which already covers the
  newest-green-commit release documentation.
- **Tests**: new harness/benchmark for 30-commit walk timing;
  unit tests for walk observability hooks, deadline value, and
  concurrent lookup batching with a fake `API`.
- **Ops**: hub logs gain a bounded number of walk lines per
  `ReleasePlan` call (at most `maxWalk` + start/done); no new
  config or migration.
- **Compatibility**: wire unchanged; Go client deadline is a
  client-side `withDeadline` only — an older hub still serves
  within its own bounds, an older client still respects its own
  shorter deadline until upgraded.

## Assumptions

- The Go client's 60s deadline is the binding timeout; the hub
  itself has no shorter server-side cap for `ReleasePlan`.
- The Mac app's 3-minute wait is intentional headroom and not
  changing in this change; the Go client should stay under it.
- A full 30-commit walk is the worst case to size against;
  repos rarely sustain longer red runs, and `maxWalk` itself is
  not changing here.
- `checkRuns` pagination and `unacquiredMacOS` per-cancelled-job
  lookups are the dominant per-commit cost; batching them
  concurrently is sufficient — a full GraphQL rewrite is
  deferred (see design).

## Constitution Alignment

### I. Autonomous Collaboration

**Assessment**: PASS

Walk progress is published as durable hub logs (the hub's
existing `Logf` artifact) rather than requiring a live
observer; clients remain able to plan without the hub's
presence via the same `API` seam the fake in tests uses.

### II. Composability First

**Assessment**: PASS

Each improvement stands alone: logging alone makes the hang
visible, the longer deadline alone prevents the timeout, and
batching alone shortens the walk. None requires another hero
or a new mandatory dependency; the `releases` package remains
usable with a fake `API` without the hub.

### III. Observable Quality

**Assessment**: PASS

The timing harness and per-commit log lines are machine-
parseable evidence for the latency claim; the existing
`Plan` checks remain pinned by contract tests. Call count
and wall time become comparable across runs.

### IV. Testability

**Assessment**: PASS

`walkBack` is exercised through the `API` interface with a
fake that records calls and injects delays; timing assertions
are on observable wall time and call concurrency, not
internals. A harness that runs a 30-commit walk is part of
the plan and is specified in the spec's scenarios.

### V. Security by Default

**Assessment**: PASS

No new dependencies, no new token scopes, and log safety
rests on a specified control rather than an assumption:
walk logs carry only short SHAs and sanitized CI reasons
(FR-002 requires stripping control characters, so
attacker-controlled check-run names can neither split nor
forge entries), and the data is already exposed in
`Plan.PassedOver`. GitHub API retry, if added,
respects existing auth and does not widen privilege.

## Workflow follow-up

Post-merge workflow notes (not implementation tasks):

- Archive the change after review requirements are
  satisfied (`openspec archive release-walkback-observability`
  with appropriate `--yes` or interactive confirmation).
- Verify the archived spec lands under
  `openspec/specs/release-planning/spec.md` and that
  `originating_issue: 859` threads `Closes #859` into the
  PR body.
- File the follow-up issue for the single-query GraphQL
  walk path deferred by D5 (title references this change),
  then update the `maxWalk` comment in
  `internal/releases/plan.go` to link the issue number.
