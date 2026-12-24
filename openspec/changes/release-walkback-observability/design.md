## Context

`internal/releases/plan.go:walkBack` implements the
ship-compatible release target walk: starting from
`HEAD`, it walks first-parent back up to `maxWalk = 30`
commits, stopping at the newest commit whose CI passed,
never past the latest tag. Each step costs:

- `ciCheck` → `checkRuns` (`GET repos/:owner/:repo/
  commits/:sha/check-runs?per_page=100`, one page per
  commit, paging when ≥100 runs),
- plus, when the workflow declared no `ci_checks`, one
  `GET repos/:owner/:repo/actions/jobs/:id` per cancelled
  job (`unacquiredMacOS`),
- plus `readCommit` (`GET repos/:owner/:repo/commits/:sha`)
  for the parent SHA to continue,
- plus once per walk the latest tag's commit if the walk
  might reach it (`walkStop`).

So 30 red commits is ~60 serial calls in the best case,
90-150 when each commit has a few cancelled macOS jobs.

The Go client's `ReleasePlan` wraps that walk in a one-
minute `withDeadline` (`internal/api/client.go:689`), while
the Mac app waits 3 minutes over the wire. `Hub.Release
Plan` (`internal/hub/release.go:44`) logs nothing while
the walk runs, so a long planning call looks like a hang
until the deadline fires. The call burst also risks GitHub
secondary rate limits, which `gh api` does not retry, and
is paid as generic timeout.

PR #771 introduced the walk; issue #859 tracks the
deadline/observability gap surfaced in its review
(discussion r5048870164). PR #771 is merged into `main`
(squash commit `7921c95`), which carries the feature; this
change branches from that merged `main`, so its inspection
sees the real walk.

## Goals / Non-Goals

### Goals

- An operator can tell a long `ReleasePlan` is making
  progress and why each commit was skipped, from hub logs
  alone.
- A full 30-commit red walk completes within the Go
  client's deadline under p95 GitHub latency plus secondary-
  limit retry headroom, with a reproducible measurement to
  prove it.
- Per-commit serial latency is cut by running independent
  lookups concurrently, without changing CI gate semantics.
- Secondary-rate-limit failures are attributable, not
  silent timeouts.

### Non-Goals

- Changing `maxWalk` (30) or `GH_SHIP_DEPTH` semantics.
- Changing the CI gate (`ciCheck`, `requiredCheck`,
  `unacquiredMacOS`, `CheckCI` wording).
- Changing `CutRelease` timeouts (`cutTimeout = 2m`,
  client `CutRelease` 3m) — they already re-plan and have
  headroom.
- A full GraphQL or bulk-API rewrite of the walk. Deferred
  explicitly; see D5.
- New config, flags, or per-repo tuning. The walk and its
  deadline remain uniform.
- New dependencies.

## Decisions

### D1 — Measure first: a 30-commit walk harness

**Decision**: Ship a deterministic timing harness before
tuning the budget. It drives `NewPlan`/`walkBack` against
a fake `API` that can inject per-call delay, fail Nth
calls with 429, and record call count and wall time for
30 red commits (with and without cancelled macOS jobs).
Report per-commit latency, total, call count, and whether
the current and proposed deadlines would fire. Keep it as
`internal/releases/walkbench_test.go` (or `walk_timing_
test.go`) plus a `go test -run=^$ -bench` helper, not a
new binary.

**Why**: Issue #859 calls timing the walk "a good first
step" — the deadline choice should be evidence, not a
guess. A fake avoids flaking on real GitHub and lets the
review verify the budget math (FR-001, FR-005).

**Alternatives**: Benchmark against live GitHub (flaky,
requires token, can't hit 30 red commits on demand) —
rejected; ad-hoc manual curl — rejected as unrepeatable.

### D2 — Log walk progress on the hub, bounded and structured

**Decision**: `Hub.ReleasePlan` logs walk start/done, and
`walkBack` (or a thin `walkBack` wrapper that takes a
logger) logs one line per visited commit: index, short
SHA, CI disposition (pass/fail reason truncated), elapsed
since walk start. Use the hub's existing `opts.Logf`
plumbing (`internal/hub/opts.go:Logf`) — no new log
system. Cap at `maxWalk + 2` lines per call, truncate
CI detail to a fixed width, sanitize untrusted CI text
(newlines, carriage returns, ANSI escapes, and
non-printable characters stripped or replaced, so a
check-run name can never split or forge log entries),
always pass untrusted CI detail to the logger as a
format argument rather than as the format string (so `%`
verbs surviving sanitization are never interpreted), and
emit at the hub's normal
level so it appears in `gh-hud hub --debug` and journal.

Wiring: `Hub.ReleasePlan` passes a `logf func(string,
...any)` into `releases.NewPlan` via `PlanOptions` or a
context value; `walkBack` and `ciCheck` use it. When no
logger is present (direct `releases.NewPlan` in tests)
the lines are omitted — tests can pass a buffer logger to
assert.

**Why**: Solves the "looks like a hang" directly, cheapest
fix, and satisfies FR-002/FR-003. Matches the review's
first option verbatim.

**Alternatives**: Client-side progress streaming (needs
new RPC streaming contract) — rejected for scope; metrics
counter without logs (visible only in dashboards) —
rejected as not operator-visible.

### D3 — Make the deadline fit the walk: 1m → 2m on the Go client

**Decision**: Change `internal/api/client.go:ReleasePlan`
from `withDeadline(ctx, time.Minute)` to `withDeadline
(ctx, 2*time.Minute)`. Keep the `withDeadline` helper's
semantics (only applies when the caller had no deadline).
Document the budget above `maxWalk` in a comment: 30
commits × (2 baseline calls + up to 3 `actions/jobs`)
≈ 60-150 serial calls; at p95 300 ms each with one
retry window that is ~45s serial; 2m gives ~2× headroom
for secondary-limit backoff while staying safely under the
Mac app's 3m wait. No hub-side timeout change needed;
the RPC inherits the client's deadline through Connect.

`SnoozeRelease`, `ToolkitRollout` (1m), `CutRelease`
(3m) and `cutTimeout` (2m) are not changed — they are not
on the walk path, and `Cut` already plans again but can
afford its longer budget because it holds the per-repo cut
lock.

**Why**: Directly addresses the review's second option
with the smallest blast radius. 90s would be tight for
150 calls + one retry; 3m would match the Mac app and
leave no headroom for the Mac to notice a failure;
2m is the conservative-middle that existing harness
measurements validate. Wire unchanged — older hubs and
older clients keep working; a hub upgraded before its
clients simply enforces no shorter deadline of its own.

**Alternatives**: No client deadline (server-bounded) —
rejected: the UI would lose its responsiveness bound and
a hung GitHub API would hang the TUI indefinitely. Per-
repo adaptive deadline — rejected: needs persistent
calibration, overkill for 30-step bound.

### D4 — Batch the lookups per commit via bounded concurrency

**Decision**: Keep the walk sequential across commits
(because the next SHA depends on the parent), but make
each commit's independent fan-out concurrent:

- Inside `ciCheck` when `required` is empty and check runs
  contain cancelled jobs, resolve the `unacquiredMacOS`
  checks with an `errgroup` limited to `N = 4` concurrent
  `actions/jobs` calls (the GitHub secondary-limit guidance
  is to keep parallelism low; 4 is a common safe default
  and is tuned by measurement in D1). Propagate the first
  error; the rest cancel via the walk's `ctx`
  (`errgroup.WithContext`), and the walk itself checks
  `ctx` between commits so a cancelled caller stops the
  walk promptly rather than at the deadline.
- No new call is added; the total count is identical to
  serial. Wall time per commit with `k` cancelled jobs
  drops from sum to max of those `k` calls.

Do not parallelize across commits — that would need to
prefetch parents ahead of the walk and breaks the
first-parent linear dependency. Do not batch check-runs
pages across commits — each page is per-SHA.

Implementation seam: `unacquiredMacOS` already takes
`ctx`; the caller gates concurrency with
`golang.org/x/sync/errgroup` (already in `go.mod`) or a
semaphore channel. Keep `checkRuns` serial per commit —
its pagination is at most one extra page in practice.

**Why**: Realizes the review's third option at minimal
risk. The worst case (30 × 3 cancelled jobs) goes from
~90 extra serial calls to ~30 bursts of 3 concurrent,
saving ~60 × p95. Semantics preserved by construction
(FR-008 is pinned by a before/after harness).

**Alternatives**: Full cross-commit parallel walk
(rejected — violates first-parent dependency, races past
latest-tag check); GraphQL single-query walk (rejected
for this change — needs new query, schema review, and
still needs per-commit `actions/jobs` until check-run
fields expose macOS runner acquisition; tracked as
follow-up).

### D5 — Defer a true bulk API / GraphQL optimization

**Decision**: Document the deferred path in `plan.go`
and in this design, not in code: a single GraphQL query
could fetch the last 30 first-parent commits with their
check conclusions in one round-trip, removing the
per-commit `check-runs` call entirely. That is the right
long-term fix for secondary-limit pressure, but it is not
in this change because it requires a new API surface,
pagination handling for jobs, and a migration of the CI
gate's "no check runs = not green" and macOS capacity
semantics to GraphQL fields that do not yet exist. File a
follow-up issue and reference it from the comment above
`maxWalk`.

**Why**: Keeps this change shippable and reviewable while
preserving the observation that the call burst still
risks secondary limits even after D4. The retry/backoff in
D6 covers the interim.

### D6 — Make secondary limits attributable

**Decision**: In `internal/gh/client.go`'s `Client.REST`
(the HTTP-status seam `releases.API` uses), detect an
HTTP 429 whose body contains GitHub's secondary-limit
message (`"You have exceeded a secondary rate limit"`,
matched case-insensitively as a substring of the
response body so variant casing or wording still
classifies the response),
surface that class as a
named sentinel (`ErrSecondaryLimit`) so `walkBack` and
`Hub.ReleasePlan` can log it distinctly, and retry that
class at most once per call with a single bounded backoff
step (e.g., 1s) after checking the caller's deadline —
if the retry would overrun it,
fail fast with a message naming the limit rather than
letting `context.DeadlineExceeded` be the only signal.
Every other failure class — 5xx, transport timeouts,
context cancellation, malformed payloads — is not
retried: the walk fails immediately and the cause
surfaces.

**Why**: The issue notes the burst "also risks GitHub
secondary rate limits, which `gh api` does not retry."
Without this, a burst of 60+ calls can turn into a
timeout that looks like the walk hung. FR-007 makes that
attributable.

**Alternatives**: No retry, just surface 429 directly —
acceptable fallback if the retry would need a new
dependency; the requirement is the distinguishability,
retry is the stretch.

### D7 — Wiring and test seams

**Decision**: No new exported types beyond a `WalkLogger`
or `PlanOptions.Logger` func field. Keep `API` as
`REST(ctx, path, out) error` so fakes stay trivial. Tests
inject a `logBuf` and a `delayAPI` that records
timestamps; assertions are on log line count, elapsed
growth, deadline non-violation, and call concurrency, not
on log formatting internals. Interpolated path values are
validated at the walk's edge — SHA 40-hex, job ID
numeric, owner/name matching GitHub's naming rules
(alphanumerics and hyphens, no slashes or dot-segments,
within GitHub's length bounds) — so a malformed upstream
response or caller-supplied repo value fails fast
instead of escaping the request scope.

## Coverage Strategy

This design is the coverage-strategy artifact Constitution
IV requires for the new code: the walk harness and logging
in `internal/releases`, the bounded concurrency in
`internal/releases/gate.go`, the deadline in
`internal/api/client.go`, and the secondary-limit sentinel
in `internal/gh/client.go`.

- **Unit tests only, in `internal/releases`,
  `internal/api`, and `internal/gh`.** The walk is driven
  through the same `API` seam the existing tests use — a
  fake `REST` that records paths and start times, injects
  per-call delay, and can fail the Nth call with a 429
  carrying the secondary-limit body, a bare 429, or a 502 —
  so the sentinel's detection predicate (task 5.1) and its
  no-retry complement (task 5.2) are pinned in unit tests.
  No integration or e2e tier: GitHub itself is never
  contacted, so a 30-commit red run is reproducible on
  every `go test`.
- **Behavioral assertions, not internals.** Wall-time
  windows (p50/p95 delay injection), call-count equality
  between serial and concurrent paths, exact log-line
  counts and their monotonic elapsed fields, and
  deadline non-violation — never log formatting or
  private state.
- **Ratchet baseline.** The FR-001 harness records the
  30-commit walk's total wall time and call count before
  and after the concurrency change; task 6.2's
  `go test -race -count=1 ./...` run is the gate the
  budget comparison must hold inside (2m), with the Mac
  app's 3m wait staying above it.

## Risks / Trade-offs

- **Log volume**: At most 32 lines per `ReleasePlan` call,
  worst case once per hub poll of Releases — acceptable.
  Truncation prevents a malicious check-run name from
  bloating logs. No secrets in walk state (only short SHAs
  and CI reasons already in `PassedOver`).
- **2m deadline feels long in the TUI**: The TUI shows a
  spinner; a 90-120s spinner is noticeable but better than
  a timeout that forces a retry. The harness lets us tune
  to 90s if measurements prove 2m is slack; the change is
  one line.
- **Concurrency adds non-determinism**: Bonded by `ctx`
  cancellation and a fixed semaphore; no shared mutable
  state. `errgroup` errors are deterministic (first).
  Tests pin call count equality between serial and
  concurrent paths.
- **GitHub API contract**: Check-runs and jobs shapes are
  stable. GraphQL deferral means we do not take on a new
  unstable query now.
- **Back-compat**: An older `gh-hud` binary keeps its 1m
  deadline — no server flag to force it longer. Operators
  who need the fix must upgrade the client; the hub alone
  cannot extend a client's deadline. This is acceptable —
  the client is `cmd/gh-hud`.
- **Not fixing `maxWalk`**: A repo with 100 red commits
  still won't release; that is intentional ship semantics
  and out of scope per goal non-goals.
