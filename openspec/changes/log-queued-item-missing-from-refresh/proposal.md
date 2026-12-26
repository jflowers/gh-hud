# Proposal

## Why

When a queued item is absent from the latest GitHub refresh, the
hub silently skips it on every auto pass and the log says nothing
(`internal/dispatch/dispatch.go` hits `!row.Starts()` and
`continue`s). `Plan` marks the row `Missing` with "not in the
latest refresh" (`internal/dispatch/queue.go`), so only the plan
view shows it while it is happening. Issue #902 reports an item
(#761) sitting unstarted for ~16 hours (last failed start Dec 24
19:59, next start Dec 25 11:57) while `gh-hud status` at 11:43
showed "not in the latest refresh" despite the issue being open
and assigned. The GitHub API limit was exhausted ~11:42, which
may explain the missing refresh, but the hub log cannot confirm
it. The refresh already collects the cause (`FetchResult.Errors`
and `FetchResult.CutShort`) but `Hub.fetch` never logs them.

## What Changes

- **Hub logs refresh diagnostics when they change.** When
  `FetchResult.Errors` or `FetchResult.CutShort` is non-empty,
  `Hub.fetch` MUST log them via the hub's log seam
  (`Options.Logf`, reached as `h.opts.Logf`) before publishing
  the snapshot, naming each failed section and each cut-short
  section with shown/total, every line single-line and
  sanitized (FR-001). A section is logged when it starts, when
  its error changes and when it ends, never on every fetch.
- **Dispatcher logs a queued skip once, not every pass.** When a
  queued row has `Missing == true` on an auto pass, the dispatcher
  MUST log `queued <task> <ref> missing: not in the latest
  refresh` once on transition into missing, and MUST NOT repeat
  it on subsequent passes while the condition holds.
  Hand-started entries (`Expires != 0`) share this missing edge
  when their plan row is `Missing` (design D4); the auto pass
  still never starts them.
- **Return or removal is also logged once.** When a previously
  missing queued item reappears in the refresh (its plan row is
  no longer `Missing`) the dispatcher MUST log
  `queued <task> <ref> back in refresh` once. When a missing
  entry leaves the queue by any path (`Unqueue`, `queueStarted`,
  expiry) the dispatcher MUST log that it left once. Neither
  reappearing nor leaving MUST log every pass.
- **Cause is named when the hub knows it.** When the last fetch
  had errors or cut-short sections, the queued-missing log line
  MUST append the cause, e.g.
  ` (refresh: assigned-prs failed, queue-sweep cut short
  50/87)`. The cause comes from the last `FetchResult` threaded
  from `Hub` to `Dispatcher`. When the cause is unknown the line
  MUST NOT invent one.
- **No per-pass noise.** Repeated missing state across consecutive
  auto passes MUST NOT emit additional log lines. Manual
  `TryQueued` / `StartByHand` paths keep their existing
  `queueRefused` / `queueStarted` log discipline.

Not changing: when a queued item starts (`PlanRow.Starts()` true),
how `Plan` marks `Missing`, the plan view's `Note`, or the
API/snapshot shape. Logging is via the existing `Logf` seams
(`Options.Logf` reached as `h.opts.Logf`, `Dispatcher.logger()`).

## Capabilities

### New Capabilities

- `dispatch-queue-observability`: diagnostic logging that makes
  refresh completeness (section errors, cut-short sections) and
  the skip state of queued items that are absent from the latest
  refresh visible in the hub log, edge-triggered once per
  transition with optional cause attribution.

### Modified Capabilities

None. `openspec/specs/` holds only `.gitkeep`; this change
establishes the first capability. No existing requirement text
changes.

## Impact

- **Code**: `internal/hub/hub.go` (fetch diagnostics log and
  threading to auto pass), the hub tests' `fakeDisp` and the
  other `internal/hub`'s `Dispatcher` implementors
  (`internal/hub`'s `Dispatcher` interface gains
  `RecordRefreshDiagnostics`; `internal/hub/hubtest/fake.go`
  implements `hub.Backend` only, so it is untouched;
  TestUIStaysAClient keeps the boundary),
  `internal/dispatch/dispatch.go` and
  `internal/dispatch/queue.go` (edge-triggered missing/return
  logging, state to suppress per-pass repeats), plus unit and
  integration tests that queue an item, run passes without it in
  items, and assert exactly one message per edge.
- **APIs**: None. `Hub.Logf` output is operational text, not a
  proto/snapshot field. Existing snapshot and proto shapes stay
  additive per constitution IV.
- **Dependencies / config**: None. Uses existing `logf` seams;
  no new config knobs.
- **Docs**: README dispatch/queue observability note will mention
  the new log lines in the same PR (CHANGELOG `[Unreleased]`).

## Constitution Alignment

### I. The Owner Decides

**Assessment**: PASS. No decision automation changes. The change
only makes the owner's queue and the refresh it depends on
visible in the log the owner reads.

### II. Never Lose Work

**Assessment**: PASS. Queue persistence (`queue.json` temp-file +
rename) and dispatch preflight are untouched.

### III. Fail Closed, and Say Why

**Assessment**: PASS — this is the principle the change serves.
Today a held skip and a partial refresh are silent ("fail
closed" with nothing to read). After, each refusal/wait path that
was hidden (queued missing, section failed, section cut short)
is visible with its reason, satisfying "MUST be visible with its
reason".

### IV. One Hub, Many Clients

**Assessment**: PASS. Only `Hub` and `Dispatcher` (the hub side)
log. Clients and snapshot consumers are untouched; log text never
replaces snapshot truth.

### V. Least Access

**Assessment**: PASS. Only reuses `gh` data `FetchAll` already
collected (`Errors`, `CutShort`). No new token or secret handling.
Logged ref (`owner/repo#N`) is already validated (`Ref()` shape).

### VI. Tests Prove Behavior

**Assessment**: PASS. Every log edge MUST have a test that fails
without it (including no-log-again cases, return, removal, and
cause-attribution branches), per the tasks' pinning. Tests run
without network, config, or timing dependency (channels/determinism
seams as existing dispatch tests use).
