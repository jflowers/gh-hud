# Tasks

## 1. Dispatcher: detection, validation, and pinned guards

- [x] 1.1 Pin the one-open and in-flight marker
  disciplines (FR-001, FR-002): the `d.epics`
  check, the `wrappingUp` check, and
  `wrappingUp[repo]=true` happen as one atomic
  `d.mu` critical section completing before any
  I/O, cleared on every return via the existing
  `defer delete` (registered immediately after the
  atomic step, so panic unwinding clears it too).
  Extend the channel-synchronized
  `TestWrapUpRelease_OneAtATime` shape: a second
  call while the first is blocked mid-I/O is
  refused with the exact `is being opened` error
  and makes no GitHub write; a call while an
  enrolled epic is open is refused with the exact
  `already has an open wrap-up epic` error; two
  concurrent calls with no open epic result in
  exactly one proceeding; a call
  for a different repo proceeds; after a
  read-failure return the marker is cleared so a
  retry proceeds. Deleting the marker assignment —
  or moving either check outside the combined
  critical section — must fail the test. Verify
  with
  `go vet ./internal/dispatch` and
  `go test -race -run TestWrapUpRelease -count=1
  ./internal/dispatch`.
- [x] 1.2 Implement detection before each
  deterministic-title POST (FR-003). Ordering:
  FR-008 validation (task 1.4) completes before
  any rest-seam call this task issues — detection
  never runs with an unvalidated repo or tag.
  Detection: before posting
  the piece `Cut release <tag> of <repo>` and the
  epic `Release <repo> <tag>`, look up open issues
  authored by the authenticated owner with that
  exact, case-sensitive title in the target repo
  through the existing `rest` seam — the owner is
  the login of the credential the rest seam
  authenticates as, resolved fresh at the start of
  the attempt (never cached across restarts; an
  unresolvable identity fails closed), and the
  comparison is the issue's author login —
  paginating through at most 10 pages of 100 and
  failing closed with an error naming that cap
  beyond 1000 open issues;
  reuse the found issue instead of posting; a
  same-titled issue from any
  other author is never reused; two owner-authored
  matches fail closed naming both refs; on a lookup
  error fail closed — return the error, post
  nothing. Verify with
  `go test -race -run TestWrapUpRelease -count=1
  ./internal/dispatch`.
- [x] 1.3 Add the partial-failure retry test
  (FR-003): fake `ghPost` so the piece POST succeeds
  and the epic POST fails (reuse the `failOn` seam),
  then retry — assert the retry's detection finds and
  reuses the owner-authored piece (exactly one
  owner-authored issue with title `Cut release v1.3.0
  of acme/tool`), opens and enrolls the epic, and
  returns the exact refs and mutation log. Also cover
  an alien same-titled issue from another author
  (not reused, not enrolled), two owner-authored
  matches (refused naming both refs, no POST),
  detection-fails-closed (lookup error → refused, no
  POST), the restart shape (a fresh dispatcher
  sees the orphan on GitHub and reuses it), and the
  wiring idempotency contract (a reused piece skips
  the piece comment; re-applying an existing label
  is a no-op; a wiring failure's error names what
  completed, and the retry reconciles from there).
  Deleting the detection lookup must fail the test.
  Verify with
  `go test -race -run TestWrapUpRelease -count=1
  ./internal/dispatch`.
- [x] 1.4 Validate wrap-up inputs before any GitHub
  request (FR-008): reject, never normalize. Repo
  must be exactly `owner/name` — one `/` separating
  two parts, each 1–100 characters from ASCII
  letters, digits, hyphen, underscore, and dot,
  starting and ending alphanumeric (so `..`,
  dot/hyphen-led parts, whitespace, control
  characters, `%`, and an embedded `/` are refused).
  Tag must be a version accepted by
  `semver.IsValid` (leading `v`, optional
  prerelease/build metadata) with a total length of
  at most 64 characters, checked alongside the
  existing `CheckCaseID` and
  before any path, title, or body is built; failures
  return `ErrWrapUp`
  naming the invalid value exactly as received with
  zero GitHub requests. Table-driven tests for
  `../../etc`, `acme/`, `a b/c`, ` acme/tool `
  (whitespace — refused, not trimmed), control
  characters, a malformed tag, and a valid-semver
  tag longer than 64 characters; deleting a
  validation check must fail its case. Verify with
  `go test -race -run TestWrapUpRelease -count=1
  ./internal/dispatch`.

- [x] 1.5 Phase checkpoint (MP-018): `go vet
  ./internal/dispatch` and
  `go test -race -count=1 ./internal/dispatch` pass
  green before phase 2 begins; no test in the
  package is skipped or t.Skip'd to get there.

## 2. Add the same guard at the hub

- [x] 2.1 Add `Hub.wrappingUp map[string]bool`
  guarded by a new `h.wrapMu`, mirroring
  `Hub.CutRelease`'s `h.cutting` under `h.cutMu`
  (FR-004): set before `d.WrapUpRelease`, deferred
  clear on return; overlapping same-repo RPCs are
  refused with an `is being opened` error naming the
  repo and make zero dispatcher calls. Verify with
  `go vet ./internal/hub`.
- [x] 2.2 Add a hub test (FR-004): the dispatcher's
  `WrapUpRelease` blocks on a channel; two concurrent
  `Hub.WrapUpRelease` calls for the same repo —
  exactly one reaches the dispatcher (assert the call
  count), the other is refused promptly with the
  exact error; different repos proceed concurrently.
  Channel-synchronized, no sleeps. Verify with
  `go test -race -run Hub_WrapUp -count=1
  ./internal/hub`.

- [x] 2.3 Phase checkpoint (MP-018): `go vet
  ./internal/hub` and
  `go test -race -count=1 ./internal/hub
  ./internal/dispatch` pass green before phase 3
  begins.

## 3. Expose in-flight wrap-up to clients

- [x] 3.1 Add the in-flight list to the snapshot and
  its proto projection (FR-005): hub snapshot
  `WrappingUp []string` managed under `h.wrapMu`,
  cleared on the hub update after `d.WrapUpRelease`
  returns; proto Snapshot field
  `wrapping_up_repos` (`repeated string`, additive —
  next free field number); a line in
  `internal/api/convert.go`; a non-zero
  `["acme/tool"]` value in the round-trip test; run
  `make proto`. Older clients must still decode the
  snapshot. Verify with
  `make proto && go test -race ./internal/api`.
- [x] 3.2 Disable the Mac app's Wrap Up affordance
  while its repo is in the in-flight list (FR-005):
  read `wrapping_up_repos` from the snapshot and
  disable the button for that repo for the duration.
  Verify with `make mac-check` (button state asserted
  against a mocked snapshot).
- [x] 3.3 Pin the owner-only requirement (FR-006):
  tests for the follower refusal (no GitHub request
  made), a pull request or closed issue named in the
  wrap list (fails with `ErrWrapUp` naming the
  issue, no POST), and `ErrBadCaseID` for the id.
  Each must fail when its covering check is deleted.
  Verify with
  `go test -race -run TestWrapUpRelease -count=1
  ./internal/dispatch`.

- [x] 3.4 Phase checkpoint (MP-018): `make proto` is
  current and
  `go test -race -count=1 ./internal/api
  ./internal/dispatch ./internal/hub` pass green
  before phase 4 begins.

## 4. Docs, polish, and final verification

- [x] 4.1 Add a `CHANGELOG.md` Unreleased entry
  under `Fixed` for
  `dispatch: guard the one-open wrap-up epic across
  GitHub I/O so a retry cannot double-open`
  referencing #630, and update `README.md` to
  document the Wrap Up affordance disabling while a
  wrap-up opens (the affordance change is
  user-facing, not conditional). Verify
  `go vet ./...` still passes.
- [x] 4.2 Run full verification:
  `go test -race -count=1 ./...`,
  `golangci-lint run ./internal/dispatch
  ./internal/hub ./internal/api`,
  `make proto-breaking` (must be compatible — the
  field is additive), `make mac-check` and
  `make android` (proto changed). Attach the
  `release_wrapup` test output to the PR
  description.
- [x] 4.3 Re-read the specs delta: each of
  `wrapup-epic/FR-001` … `FR-008` still has a task
  covering it (above) and a test pinning it —
  FR-007 in particular (channel synchronization, no
  sleeps/polls/short deadlines, tests fail when
  covering code is deleted, `-race`, no developer
  git/gh state) must be audited against every new
  test; delete or clarify any orphaned assumption
  before requesting review. Verify
  `openspec validate fix-wrapup-epic-guard-toctou`
  passes.

## Workflow follow-up

- Archive the change after review
  (`openspec archive fix-wrapup-epic-guard-toctou`
  with confirmation) and verify the archived spec
  lands at `openspec/specs/wrapup-epic/spec.md`.
- Confirm the PR body threads `Closes #630` via
  `originating_issue: 630` in `.openspec.yaml`.
