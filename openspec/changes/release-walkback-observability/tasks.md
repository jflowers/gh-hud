# Tasks

## 1. Measure before you fix — timing harness and budget

Foundational phase: makes the walk's cost evidence
visible so the deadline and concurrency can be sized
from data, not guesswork. Blocks all later phases.

- [x] 1.1 Create `internal/releases/walk_timing_test.go`
  with a fake `API` (`REST` records path, start time,
  injected delay) that drives `walkBack` through a 30-
  commit red run (each `check-runs` fails, no `ci_checks`
  so 0 extra `actions/jobs` in baseline, 3 cancelled jobs
  in stressed variant) and reports per-commit latency,
  total wall time, call count, and whether the 60s budget
  would have fired; verify with
  `go test ./internal/releases -run TestWalkTiming_ -count=1`
  that both variants run and print their budgets.

- [x] 1.2 Add budget comment above `maxWalk` in
  `internal/releases/plan.go` documenting per-commit call
  model (1 `check-runs` page + 1 `commits/<sha>` parent +
  1 `actions/jobs/<id>` per cancelled job; ~60 calls for
  30 red commits, ~150 with 3 cancelled jobs each) and
  reference FR-005; verify `go vet ./internal/releases`
  passes.

- [x] 1.3 Run the harness from 1.1 under p50 (150 ms) and
  p95 (300 ms) injected delays, record the totals in a
  comment on the test or in `design.md`'s D3 rationale,
  and confirm the p95 30-commit total exceeds 60s
  serial but fits 2m — `go test -run TestWalkTiming_Full
  -count=1 -v` must show the before/after budget
  comparison.

## 2. Hub walk observability — structured progress logs

Depends on 1 (budget known). Landing the "log the walk's
progress on the hub" option.

- [x] 2.1 Extend `PlanOptions` in
  `internal/releases/plan.go` with
  `Logger func(string, ...any)` (nil means no logging) and
  thread it through `chooseCommit` → `walkBack` → `ciCheck`
  call sites where walk progress is observable; verify
  `go vet ./internal/releases` still passes and existing
  callers need no change (nil logger).

- [x] 2.2 Wire the logger in `internal/hub/release.go`:
  `Hub.ReleasePlan` creates a start timestamp, logs walk
  start with repo, short HEAD and `maxWalk`, passes a
  `Logf`-backed logger into `releases.NewPlan`, and logs
  walk done with chosen SHA or failure and total elapsed;
  verify `go vet ./internal/hub` passes and
  `Hub.ReleasePlan` still returns the same `Plan` for a
  green HEAD.

- [x] 2.3 In `internal/releases/plan.go:walkBack`, emit
  one bounded line per visited commit (index, short SHA,
  CI fail reason truncated to 120 chars, sanitized —
  newlines, carriage returns, ANSI escapes, and
  non-printable characters stripped or replaced — and
  passed to the logger as a format argument, never as
  the format string, so `%` verbs cannot be interpreted;
  elapsed since walk start) and a final line with chosen
  SHA or stop
  reason; cap at `maxWalk + 2` lines, never log tokens or
  full messages; verify with a test in
  `internal/releases/walk_timing_test.go` (or new
  `walk_logging_test.go`) that a 5-commit red walk emits
  exactly 7 lines and each after the first carries an
  increasing elapsed.

- [x] 2.4 Add test for log bounding and redaction in
  `internal/releases/walk_logging_test.go` (or extend
  2.3's file): walk with a commit whose CI detail
  contains a fake token string and a check-run name
  embedding `\n` and ANSI escapes — assert the logged
  line contains neither the token nor any control
  character and stays a single line, and that a
  30-commit walk
  never emits more than 32 lines; verify
  `go test ./internal/releases -run TestWalkLogging -count=1`
  passes.

## 3. Deadline that fits the walk — Go client 60s → 2m

Depends on 1 (evidence) and 2 (observability landed so
the longer wait is not silent). Landing the "make the
deadline fit the walk" option.

- [x] 3.1 Change `withDeadline(ctx, time.Minute)` to
  `withDeadline(ctx, 2*time.Minute)` in
  `internal/api/client.go:ReleasePlan`, add comment citing
  FR-004 and the budget from 1.2, and confirm `withDeadline`
  still respects a caller-supplied tighter deadline;
  verify `go vet ./internal/api` passes.

- [x] 3.2 Add pinning test `internal/api/client_release_deadline_test.go`
  that calls `Client.ReleasePlan` with a fake hub that
  delays 90s and asserts the 60s-old harness would have
  timed out while the new 2m deadline succeeds, and that
  a context already carrying a 30s deadline still fires at
  30s; verify `go test ./internal/api -run Deadline -count=1`
  passes.

## 4. Per-commit lookup batching — bounded concurrency

Depends on 1 and 2. Landing the "batch the lookups per
commit" option at minimal risk: concurrency only within a
commit, not across commits.

- [x] 4.1 In `internal/releases/gate.go:ciCheck`, when
  `required` is empty and `checkRuns` contain `k` cancelled
  jobs, resolve the `k` `unacquiredMacOS` lookups with an
  `errgroup.Group` limited to 4 concurrent
  `actions/jobs/<id>` calls (semaphore or
  `golang.org/x/sync/errgroup` already in `go.mod`),
  propagating the first error and cancelling the rest via
  `ctx`; verify `go vet ./internal/releases` passes and
  call count is unchanged from serial (instrument fake
  `API` in test).

- [x] 4.2 Add test `internal/releases/gate_concurrency_test.go`
  that fakes `API.REST` with per-call start timestamps for
  a commit with 3 cancelled macOS jobs, asserts the three
  `actions/jobs` calls overlap in time (wall near max not
  sum) and that the CI verdict equals the serial path's
  verdict (green/red, `never got a macOS runner`
  annotation preserved); assert a context cancelled
  mid-fan-out aborts the lookups promptly; verify
  `go test ./internal/releases -run TestConcurrent
  -count=1`
  passes.

- [x] 4.3 Document the concurrency bound `N = 4` in a
  comment above the errgroup in `internal/releases/gate.go`,
  explain why 4 (GitHub secondary-limit guidance, p95
  headroom, bounded burst), and add a follow-up note
  referencing the deferred GraphQL path (D5); verify
  `golangci-lint run ./internal/releases` is clean for the
  touched file.

## 5. Secondary-rate-limit attribution and retry

Depends on 4 (burst still exists). Makes the remaining
risk attributable instead of a silent timeout.

- [x] 5.1 In `internal/gh/client.go`'s `Client.REST` (the
  HTTP-status seam `releases.API` calls), detect an HTTP
  429 whose body contains `secondary rate limit`
  (case-insensitive substring match over the response
  body), expose
  as sentinel `ErrSecondaryLimit`, and ensure
  `walkBack`/`ciCheck` log it distinctly rather than as a
  generic error; verify `go vet ./internal/releases
  ./internal/gh` passes.

- [x] 5.2 Add one retry with a single 1s backoff step for
  `ErrSecondaryLimit` within the walk, bounded by
  the caller's deadline (check `ctx.Deadline()` before
  the retry and fail fast with a message naming the limit
  if it would overrun); assert a bare 429 (no
  secondary-limit body), 5xx, and transport failures are
  never retried; verify with a fake that returns a
  429 carrying the secondary-limit body once then success
  — walk continues — and with a fake that always returns
  that 429 — error names the limit;
  `go test ./internal/releases -run SecondaryLimit
  -count=1` passes.

- [x] 5.3 Defer the true bulk-API (GraphQL) path:
  add comment above `maxWalk` in
  `internal/releases/plan.go` pointing to the follow-up
  issue for a single-query walk (the issue itself is filed
  post-merge per the proposal's Workflow follow-up; the
  comment references this change by name and gains the
  issue number then) — no code, just the pointer;
  verify `go vet ./internal/releases` passes.

- [x] 5.4 Validate interpolated path values in the walk:
  before a SHA, job ID, or repo owner/name reaches a REST
  path in `internal/releases/plan.go` (walkBack,
  walkStop, readCommit callers) and
  `internal/releases/gate.go` (`unacquiredMacOS`), assert
  a SHA is 40 hex characters, a job ID is numeric, and an
  owner/name matches GitHub's naming rules
  (alphanumerics and hyphens, no slashes or
  dot-segments, within GitHub's length bounds), failing
  the walk with an input error otherwise; verify with a
  fake returning a
  malformed parent SHA (`../etc`), a non-numeric job ID,
  and a repo value with an embedded `/`
  — `go test ./internal/releases -run TestPathValidation
  -count=1` passes.

## 6. Polish, docs, and final verification

Integration-only: no new behavior, only the tests and docs
each earlier group owed, plus the cross-phase gate.

- [x] 6.1 Add `CHANGELOG.md` Unreleased entry under
  `Fixed` for `releases: a long walk back can outrun the
  ReleasePlan deadline with nothing logged` referencing
  #859, noting the 1m → 2m deadline, hub walk logs, and
  per-commit concurrency; verify `make check` (or
  `go test -race -count=1 ./...` plus `golangci-lint`)
  still passes with the entry present.

- [x] 6.2 Run full verification: `go test -race -count=1
  ./...` and the walk harness from 1.1 with both p50/p95
  delays, and confirm the 30-commit walk now fits 2m and
  emits the expected log lines; attach the harness output
  to the PR description.

- [x] 6.3 Pin the FR-008 invariant (plan identity): with
  the same fake GitHub state the existing plan tests use,
  assert the green-HEAD walk still returns the identical
  `Plan` — same `SHA`, `Head`, `Latest`, `Suggested`,
  `PassedOver` empty, same check results — while the new
  logging and concurrency codepath is exercised (log
  lines emitted, result unchanged);
  `go test ./internal/releases -run TestGreenPlanUnchanged
  -count=1` passes.
