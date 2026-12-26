# Design

## Context

See `proposal.md` Why. Today `model.FetchAll` returns
`FetchResult.Errors` and `FetchResult.CutShort` per fetch,
`internal/dispatch/queue.go:Plan` marks a queued entry
`Missing` when its ref is absent, and
`internal/dispatch/dispatch.go:AutoDispatch` skips it with
`!row.Starts()` and no message. `Hub.fetch`
(`internal/hub/hub.go`) publishes `res` without logging
`res.Errors` / `res.CutShort`. The plan view is the only
surface that shows the skip while it is happening. The hub's
only logging seam is `Options.Logf` (`internal/hub/hub.go`),
reached as `h.opts.Logf` and defaulting to `log.Printf` — the
same seam tasks 2.1 names. That std-log default is intentional
legacy compatibility: this change routes through the existing
operational seam rather than migrating the hub's logging to
`github.com/charmbracelet/log` (Go pack CS-008 deviation
recorded; migrating the seam is out of scope). The dispatcher's
seam is `Dispatcher.logger()` (`d.logf` or std log).

## Goals / Non-Goals

**Goals:**

- Make refresh completeness (failed sections, cut-short
  sections) visible in the hub log once when it starts and once
  when it ends.
- Make a queued skip visible once on entering missing and once
  on leaving (back in refresh or removed from queue), with cause
  appended when the hub knows it.
- Keep per-pass noise at zero: repeated missing state across
  consecutive auto passes emits no new line.
- Stay additive: no proto/snapshot/API change, no config knob,
  no queue.json format change.

**Non-Goals:**

- Retrying a failed section or changing what the refresh
  fetches — only logging what `FetchAll` already returned.
- Persisting missing-logged state across hub restarts — a
  restart may re-log once, which is acceptable and matches the
  existing `autoFails` memory-only pattern.
- A plan/snapshot-visible "why missing" field — the log is the
  fix for #902; snapshot shape stays as today.
- Per-section-to-ref causality (e.g. "this PR was in
  assigned-prs, which failed") — cause is the refresh-wide
  diagnostics present on the last fetch, not a per-item mapping.

## Decisions

### D1: Hub logs diagnostics in `Hub.fetch`, not in `model`

`Hub.fetch` already holds `res` and the hub's log seam
(`h.opts.Logf`). It logs each
`res.Errors` entry as `refresh section %q failed: %v` and each
`res.CutShort` as
`refresh section %q cut short: shown %d total %d` when it
starts, and one line when it ends (`internal/hub/refreshlog.go`),
before `h.update` publishes. Logging on every fetch was dropped:
a search that always matches more than its limit would repeat its
line on every refresh, all day. Section names and error text are
external data: each line is single-line, with control
characters and line breaks mapped to spaces (the hub's
`logSafe` helper, `internal/hub/release.go`) before
interpolation, and external text is capped at 512 bytes with a
visible truncation marker so one huge error cannot flood the
journal. Alternative of logging inside
`model.FetchAll` was rejected: `model` has no log seam and
should not own operational output; callers differ in what they
want logged. Alternative of logging in `Hub.autoPass` was
rejected because `fetch` is the only place with `res` in hand
before the snapshot is visible.

### D2: Diagnostics reach the dispatcher via stored state

`Hub.autoPass` (or `Hub.fetch` before it) calls a new
`Dispatcher.RecordRefreshDiagnostics(errors, cutShort)` that
stores a defensive copy of the last fetch's diagnostics under
`Dispatcher.mu`; `AutoDispatch` reads that stored snapshot
when composing the missing line's cause suffix. The hub calls
the method through `internal/hub`'s `Dispatcher` interface
(`internal/hub/hub.go`), so the method joins that interface,
and the hub tests' `fakeDisp` grows a no-op/records
implementation in the same change — AGENTS.md's rule that new
hub-driven dispatch behavior updates the interface and its
fakes in sync. (`internal/hub/hubtest/fake.go` implements
`hub.Backend` only — `var _ hub.Backend = (*Fake)(nil)` — and
is never assigned to `Options.Dispatcher`, so the widened
`hub.Dispatcher` interface's implementors are
`*dispatch.Dispatcher` and `*fakeDisp`, both updated;
`TestUIStaysAClient` binds Fake to `hub.Backend`, which this
change does not touch.) Logging
stays best-effort: a logging failure never blocks or fails
the fetch, the snapshot publish, or the auto pass (FR-006).

Alternatives considered:

- Widen `Dispatcher.AutoDispatch(items, errors, cutShort)` —
  explicit but widens every caller (hub, tests, `queue_test.go`
  fake) and the `Hub.Dispatcher` interface.
- Have the dispatcher read `Snapshot.Res.Errors` — would
  require the dispatcher to hold a hub/snapshot reference it
  does not have today.
- Have the hub log cause inline in the dispatcher's line —
  would couple formatting across packages.

Stored state keeps the interface additive and testable: unit
tests set diagnostics to nil/empty to assert the no-cause
branch, or to a fixture to assert the cause branch, without
needing a hub.

### D3: Edge detection is in-memory per queue entry key

`Dispatcher` holds `queueMissingLogged map[string]bool` keyed by
`QueueEntry.key()` (`task|ref`), guarded by `mu`. Collision
safety: `Task` values come from the validated dispatch task
menu at every entry-creation site (`Enqueue`'s `canQueue`
refuses unknown tasks), and `Ref` is a validated
`owner/repo#N`, so neither half can contain `|` — the same
invariant the queue's own keying and `capNoted`
(`internal/dispatch/dispatch.go`) already rely on; any future
entry-creation path MUST keep
rejecting `|` in task names or switch this map to a struct key.
The logged `<task> <ref>` text is sanitized to a single line
like every other new log line (FR-001). The queued branch of
`AutoDispatch` is the only writer:

- On `row.Missing == true`: if key not in map, log
  `queued <task> <ref> missing: not in the latest refresh`
  plus cause suffix from last diagnostics if any, then add key.
  If already in map, emit nothing.
- On `row.Missing == false` and key in map: log
  `queued <task> <ref> back in refresh` once, then delete key.
  This covers the item reappearing in the refresh.
- On queue removal while key in map (`Unqueue`,
  `queueStarted` via `startQueued`, hand-start `TryQueued`
  success, expiry path): the removal site logs once that the
  queued item left and deletes the key. The `AutoDispatch`
  return path is not the only removal path, so each removal
  entry point checks the map.

Every edge log happens outside the critical section: the site
copies what the line needs (key, task, ref, cause) under `mu`,
releases `mu`, then logs — FR-006's rule that the mutex is
never held while the logger is called.

Alternative of persisting a `MissingLogged` bool on `QueueEntry`
in `queue.json` was rejected: it would change the on-disk format
for an operational log deduplication concern and would require
migration; a restart re-logging once is acceptable (queue length
is tiny, and the hub log already shows restarts). Alternative
of counting log lines per test run instead of state was rejected
because it would still log every pass.

### D4: Hand-started entries share the missing edge but not the auto path

`StartByHand` creates queue entries with `Expires != 0` that the
queued auto branch skips (`!row.Starts() || !row.Expires.IsZero()`).
The missing-edge log applies to hand-started entries too when
their plan row is `Missing`, because the owner explicitly asked
to start them and silence is still confusing. Their non-auto
start path (`startQueued`) already has its own
`queueRefused` once-per-reason log; the missing edge is
distinct and uses its own map key, so the two mechanisms do not
interfere. The `Expires` branch continues not to auto-start.

### D5: Log text is operational, not snapshot

Log lines are written via `h.opts.Logf` / `Dispatcher.logger()`,
not added to `Snapshot` or `EventNotice`. They appear in
`gh-hud serve` output (and the `serve` journal) where #902 was
debugged, without changing `hub.Snapshot`, `hub.Event`, or the
proto wire (constitution IV: additive fields only). A follow-up
could surface a missing reason in the plan `Note` field, but
that is not this change.

### D6: One formatter renders diagnostics everywhere

The hub's per-section lines (`refresh section %q failed: %v`,
`refresh section %q cut short: shown %d total %d`) and the
dispatcher's compact cause suffix
(` (refresh: assigned-prs failed, queue-sweep cut short 50/87)`)
MUST derive from one shared formatter. The formatter lives in
`internal/model` — `model.FormatDiagnostics(errors, cutShort)` —
next to the types it renders, because both callers already
import `model`; placing it in `hub` or `dispatch` would cross
the layer that owns the types. One formatter means the wording
cannot drift between the hub log and the cause suffix and the
rendering is unit-tested once. Both forms sanitize their text
per D1's single-line rule and cap length per D1.

## Risks / Trade-offs

- **Many queued items missing at once logs many lines** →
  Mitigation: queue length is small (owner-curated); one line
  per entry on edge is bounded. Hub diagnostics log when a
  section's state changes, not per fetch or per item.
- **Hub diagnostics race with dispatcher's read** → Mitigation:
  diagnostics are set by the hub under the dispatcher's `mu`
  before `AutoDispatch` reads them on the same goroutine that
  runs `autoPass`; tests drive the ordering with channels, not
  sleeps (repo test rule).
- **Restart re-logs a persistent missing** → Mitigation:
  accepted; at most one extra line per still-missing entry after
  a restart, and restarts are rare and visible.
- **Cause suffix could be stale** (fetch without queued items
  interleaves) → Mitigation: cause is "last fetch's diagnostics
  at transition time", not a per-item proof; wording is
  `refresh: ...` to make it correlational, not causal. The hub
  diagnostics line nearby carries the same timestamp.
- **Removal logging duplicates if two paths race** → Mitigation:
  map delete is guarded by `mu` and each removal site checks
  `queueMissingLogged` before logging; second path sees already
  deleted and emits nothing.

## Migration Plan

1. Deploy is additive: no config, no schema, no proto change.
   Existing `queue.json` files load unchanged; missing map starts
   empty.
2. No feature flag. If logging is too noisy, revert the commit;
   no data to migrate back.
3. Verify in staging by queuing an item and running two auto
   passes without its item in the fixture: expect exactly one
   missing line, none on the second pass, one "back in refresh"
   when reintroduced, and one hub diagnostics line when a
   section starts failing or being cut short. CI asserts the same.
4. No rollout or fleet coordination needed.

## Open Questions

None that would change the spec or task breakdown. The
`Expires != 0` handling is recorded as D4; if review prefers to
exclude hand-started entries from the missing log, the queued
branch's `Expires` guard can be kept as `continue` without
logging, isolated to one conditional (no spec change beyond
wording).
