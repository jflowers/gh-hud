# Spec Delta

## Requirement Numbering

- `release-planning-FR-001` … `release-planning-FR-008`
  are allocated by this change.
- `release-planning-FR-009` … `release-planning-FR-099`
  are reserved for future requirements.
- Sibling capabilities: none yet under `openspec/specs`;
  this delta touches no other capability.

## Purpose

A release plans the commit it would cut from `HEAD` by
walking first-parent back to the newest commit whose CI
passed, at most `maxWalk` commits and never past the
latest tag. This delta makes that walk observable, bounded
within its caller's deadline, and efficient enough that a
long run of red commits does not look like a hang.

## ADDED Requirements

### Requirement: The walk's worst-case cost is measured

`release-planning-FR-001`

The repository MUST provide a reproducible way to time a
full 30-commit walk (real or faked GitHub API) and report
per-commit latency, total wall time, and API call count so
the walk's cost can be compared against the client's
deadline.

#### Scenario: Timing a full walk before changing it

- **GIVEN** a harness that fakes `API.REST` for 30 red
  commits each returning a failing check run
- **WHEN** `NewPlan` is run through `walkBack` under that
  harness with per-call delay injection
- **THEN** the harness reports total wall time, calls made
  (at least 60 for 30 commits), and whether the existing
  60s client budget would have been exceeded

### Requirement: Hub logs walk progress while it walks

`release-planning-FR-002`

`Hub.ReleasePlan` MUST log structured progress while the
walk runs, using the hub's existing `Logf`, so an operator
can see the planning call is advancing and why each commit
was skipped. Each walked commit MUST produce at most one
progress line carrying its index, short SHA, and CI result.
Untrusted CI text (check-run names, conclusions, details)
MUST be sanitized before it reaches a log line — newlines,
carriage returns, ANSI escapes, and non-printable characters
stripped or replaced — so one walked commit can never split
its line or forge start/done markers. Sanitized CI detail
MUST also be truncated to a fixed width (120 characters),
so the at-most-one-line-per-commit bound also bounds each
line's length and the call's total log volume. Untrusted
CI detail MUST reach the logger as a format argument,
never as the format string itself, so `%` verbs that
survive sanitization cannot be interpreted by the
logger's printf-style formatting.

#### Scenario: A long walk is visibly progressing

- **GIVEN** a hub planning a release where the 5 newest
  commits all fail CI
- **WHEN** `ReleasePlan` walks from `HEAD` through those
  5 commits
- **THEN** the hub emits a start line with repo, head and
  `maxWalk`, one line per visited commit with its short
  SHA and CI detail, and a done line with chosen SHA or
  why none passed

#### Scenario: Walk logs are bounded and do not leak

- **GIVEN** any `ReleasePlan` call
- **WHEN** the walk completes or fails
- **THEN** at most `maxWalk + 2` walk lines were emitted
  and none contain tokens, email addresses, full
  commit messages, control characters, or multi-line
  injected text

### Requirement: Walk logs include elapsed time

`release-planning-FR-003`

Walk progress MUST include elapsed time since the walk
started on each line after the first, so an operator can
distinguish a slow GitHub API from a hung process.

#### Scenario: Elapsed time distinguishes slow from stuck

- **GIVEN** a walk where each GitHub call takes 300 ms
- **WHEN** the second commit's line is emitted
- **THEN** its elapsed field reflects at least 300 ms
  since walk start, and the final line reflects total
  walk duration

### Requirement: The client's deadline fits the walk

`release-planning-FR-004`

The Go client's `ReleasePlan` call MUST use a deadline
that accommodates a full `maxWalk` walk with headroom for
GitHub secondary rate-limit retries, and MUST remain
shorter than the Mac app's 3-minute wait so the client
does not out-wait the app.

#### Scenario: A 30-commit walk finishes within budget

- **GIVEN** a 30-commit red run where each commit costs
  2 GitHub calls averaging 250 ms plus up to 3
  `actions/jobs` lookups for cancelled macOS runs
- **WHEN** `gh-hud release` plans that repo through the
  Go client
- **THEN** the call returns before the client's deadline
  (the harness from FR-001 would show ~45-60s under
  those p95 assumptions) and the Mac app still waits
  longer than the Go client

#### Scenario: Existing callers supply no tighter deadline

- **GIVEN** a caller that passes a context without a
  deadline
- **WHEN** it calls `Client.ReleasePlan`
- **THEN** the client applies its 2-minute deadline; a
  caller that already has a tighter deadline keeps it

### Requirement: The walk's own call budget is documented

`release-planning-FR-005`

The walk's call model MUST be documented where the walk
lives: one `commits/<sha>/check-runs` page per visited
commit plus one `commits/<sha>` parent read, plus one
`actions/jobs/<id>` per cancelled job when the workflow
declares no `ci_checks`. This count MUST be the budget the
deadline is sized against. Before a SHA, job ID, or repo
owner/name is interpolated into one of those paths, its
shape MUST be validated — a SHA is 40 hex characters, a
job ID is numeric, and an owner/name matches GitHub's
naming rules (alphanumerics and hyphens, no slashes or
dot-segments, within GitHub's length bounds) — and a
malformed value MUST fail the walk
immediately as an input error rather than reach a path.

#### Scenario: A reviewer can audit the deadline

- **GIVEN** the comment above `maxWalk` and `walkBack`
- **WHEN** a reviewer reads it
- **THEN** they find the per-commit call breakdown and the
  worst-case total (≈ 60 plus cancelled-job lookups for
  30 commits) that justifies the deadline chosen in
  FR-004

#### Scenario: A malformed SHA fails the walk, not the scope

- **GIVEN** a commit response whose parent SHA field
  contains `/` or `..`
- **WHEN** the walk prepares its next read
- **THEN** the walk fails immediately with a validation
  error naming the malformed value, and no request is
  made outside the repo's commit scope

### Requirement: Independent lookups per commit run concurrently

`release-planning-FR-006`

For each walked commit, lookups that do not depend on each
other MUST be allowed to run concurrently up to a bounded
limit: the `unacquiredMacOS` checks for its cancelled jobs
fan out concurrently. The commit's check-runs read stays
serial per commit — its pagination is per-SHA and at most
one extra page in practice (design D4). The walk
MUST still visit commits sequentially and MUST preserve the
existing CI gate semantics. The walk MUST check its
context between commits and abort promptly when it is
cancelled, and the per-commit fan-out MUST derive from the
walk's context (`errgroup.WithContext`) so cancellation
stops in-flight lookups.

#### Scenario: A commit with cancelled macOS jobs is faster

- **GIVEN** a commit whose check runs include 3 cancelled
  jobs and whose workflow declared no `ci_checks`
- **WHEN** the walk evaluates that commit with a fake
  `API` that records call start times
- **THEN** its concurrent `actions/jobs` lookups overlap
  in time (wall time near max, not sum) and the CI verdict
  is identical to the serial implementation

#### Scenario: Concurrency is bounded and deterministic

- **GIVEN** a commit with many cancelled jobs
- **WHEN** the walk evaluates it
- **THEN** at most N concurrent `actions/jobs` calls are
  in flight (N is the chosen bound, documented in code)
  and no more total calls are made than the serial path
  would have made

#### Scenario: A cancelled walk stops promptly

- **GIVEN** a walk in progress across red commits with the
  per-commit fan-out mid-flight
- **WHEN** the caller's context is cancelled
- **THEN** the walk returns promptly with the context error
  (not at the client deadline), in-flight lookups stop,
  and no further walk log lines are emitted

### Requirement: API errors respect the caller's deadline

`release-planning-FR-007`

When a GitHub API call fails, the walk MUST distinguish
the one retryable class — an HTTP 429 whose body contains
GitHub's secondary-limit message — from every other
failure class: 5xx server errors, transport timeouts,
context cancellation, malformed payloads, and a 429
without the secondary-limit body. The message match is
normative: a case-insensitive substring search over the
response body, so variant casing or wording still
classifies the response. Only the
secondary-limit class is retryable, at most once per call
with a single bounded backoff step that first checks the
caller's deadline and fails fast (naming the limit) when
the retry would overrun it. All other failures fail the
walk immediately so the
caller can surface the cause instead of timing out.

#### Scenario: A secondary limit does not masquerade as a hang

- **GIVEN** a `check-runs` read that returns a secondary
  rate-limit response
- **WHEN** the walk retries it with backoff under the
  client's deadline
- **THEN** either the retry succeeds and the walk
  continues, or the deadline expires with an error that
  names the rate limit, not a generic timeout

#### Scenario: A server error fails the walk immediately

- **GIVEN** a `check-runs` read that returns HTTP 502
- **WHEN** the walk evaluates that commit
- **THEN** no retry is attempted, the walk stops at once,
  and the surfaced error names the HTTP status rather than
  a generic timeout

#### Scenario: A primary rate limit is not retried

- **GIVEN** a `check-runs` read that returns HTTP 429
  without the secondary-limit body
- **WHEN** the walk evaluates that commit
- **THEN** no retry is attempted, the walk stops at once,
  and the surfaced error names the HTTP status rather than
  retrying a primary limit with a fixed backoff

### Requirement: Successful plans are unchanged by the plumbing

`release-planning-FR-008`

When the walk succeeds, the returned `Plan` MUST be
identical to the pre-change walk for the same GitHub
state: same `SHA`, `PassedOver`, `Head`, `Latest`,
`Suggested`, and check results. Observability and
concurrency MUST NOT alter release semantics.

#### Scenario: Green HEAD still plans instantly

- **GIVEN** a repo where `HEAD` passes CI
- **WHEN** a release is planned
- **THEN** the walk visits exactly one commit, the plan's
  `SHA` is `HEAD`, `PassedOver` is empty, and the new
  logging and concurrency codepath was exercised but did
  not change the result

## MODIFIED Requirements

None — this is the first spec delta for the capability.

## REMOVED Requirements

None.
