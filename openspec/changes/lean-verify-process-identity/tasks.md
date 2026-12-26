# Tasks

## 1. Persist verifiable process identity with the local lean record

- [x] 1.1 Add optional `ProcStart` identity field to
  `Record` in `internal/dispatch/dispatch.go:165` so
  older `state.json` loads and newer state round-trips;
  verify with `TestRecordProcStart_RoundTripsAndOldStateLoads`
  (`go test -run TestRecordProcStart ./internal/dispatch`),
  independent subtests each on fresh `t.TempDir()` state,
  asserting exact results: old JSON lacking the field
  loads with `ProcStart` zero and no error; a
  save/load round-trip preserves the exact token; and a
  failed `saveStateLocked` returns its error while the
  state file is left byte-for-byte unmutated (FR-001's
  P0 error and P1 state-file side effects)

- [x] 1.2 Implement platform helper
  `internal/dispatch/proc.go` with
  `verifyPID(pid int, want uint64) (bool, error)` —
  `want` is the persisted `ProcStart` token, the same
  type `Record` stores, with no intermediate identity
  struct (one canonical form from `Record` to
  comparison, matching design D5) — plus build-tagged
  impls `proc_linux.go` (`/proc/<pid>/stat` field 22 +
  `btime`), `proc_darwin.go` (`ps -o lstart` fallback),
  `proc_other.go` (unsupported), injectable for tests;
  the helper validates the untrusted PID (integer,
  `> 1`, at most 2^22) before any path or command,
  builds paths with `filepath.Join`, and invokes `ps`
  via an argument array (never a shell). Tests are
  hermetic: the Linux reader takes an injectable
  procfs root pointed at a `t.TempDir()` fixture tree,
  the macOS `ps` path runs through an injectable exec
  stub, and no test reads the host's real procfs or
  runs a real `ps`. Verify with one
  `TestXxx_Description` test per contract, fresh
  fixtures each (`go test ./internal/dispatch -run
  'TestProc_'`): `TestProc_TicksMatch`,
  `TestProc_TicksMismatch`,
  `TestProc_UnreadablePIDIsUnverified`,
  `TestProc_OutOfRangePIDRejectedBeforeAnyPathOrCommand`,
  `TestProc_UnsupportedPlatformReportsUnsupported`

## 2. Gate the automatic kill after a restart on that identity

- [x] 2.1 Capture identity at launch in
  `internal/dispatch/lean.go:dispatchLean` — call the
  helper for `cmd.Process.Pid` (local path) and store
  it in `rec.ProcStart` before the atomic
  `d.records = append` / `saveStateLocked`; verify
  with `TestLeanCapture_LocalRunCarriesIdentityRemoteRunDoesNot`
  (`go test -run TestLeanCapture ./internal/dispatch`),
  independent subtests with fresh state asserting exact
  results: a dispatched local lean record carries a
  non-zero identity that survives the save; a remote
  dispatch leaves `ProcStart` exactly zero; and when
  capture fails (helper stubbed to error) the run is
  still recorded with `ProcStart` exactly zero while
  the capture failure is logged with its reason
  through the logger seam (FR-001's zero-value
  fallback side effects)

- [x] 2.2 Gate the `past leanMaxRun && PID>1`
  `Kill(-PID,TERM)` branch in
  `internal/dispatch/lean.go:333` for `Machine==""`
  non-finished lean records on `verifyPID(pid,
  rec.ProcStart)` — kill only on match; otherwise skip
  the kill, do not treat the PID as alive for
  termination, and fall through to the finish path.
  Verify as independent `t.Run` subtests — one
  contract per subtest, each building fresh dispatcher
  state and each failing when the code it covers is
  removed, never one bundled assertion list — under
  the parent `TestReapLeanLocked_IdentityGate`
  (`go test ./internal/dispatch -run
  TestReapLeanLocked_IdentityGate`):
  - `verified_stale_pid_is_killed` — a post-restart
    record whose stored identity matches the current
    one: assert the exact `Kill(-PID,TERM)` signal and
    target (FR-002)
  - `recycled_pid_is_not_killed_and_finishes` — the
    PID was recycled to a process with a different
    start time: no signal, and the record reaches a
    terminal state instead of stalling (FR-002)
  - `missing_identity_is_not_killed_and_finishes` —
    a post-restart record with zero stored identity:
    no signal, and the record reaches a terminal
    state with its named reason (FR-003)
  - `invalid_pid_rejected_before_signal_or_path` —
    PID ≤ 1 and out-of-range values are rejected
    before any signal, path construction, or command
    (FR-002)
  - `same_incarnation_child_still_capped` — a record
    with `StartedAt >= hubStartTime` keeps the
    existing cap-kill even when `ProcStart` is zero
    (FR-002's incarnation-ownership precedence over
    FR-003)
  - `non_lean_records_unaffected` — records with
    `Agent == ""` or `Machine != ""` keep current
    behavior (FR-006)
  - `every_suppressed_kill_logged` — each suppression
    emits the exact FR-003 log line (record id, pid,
    reason) through the logger seam

- [x] 2.3 Implement bounded-kill-window fallback used
  when `verifyPID` reports unsupported — capture
  `hubStartTime` in `Dispatcher` exactly once per hub
  incarnation, at `Dispatcher` construction (`New`, the
  same point at which persisted state is loaded); a
  later state load or reload MUST NOT reset it (per
  design D3 and spec FR-002/FR-004 — resetting would
  re-arm the FR-004 window indefinitely). Allow
  auto-kill only while `now.Sub(hubStartTime) <
  min(2*leanMaxRun, 30 minutes)` — the minimum of the
  two bounds, never either value alone; past that
  window never kill without verification. All
  bounded-window tests MUST use an injected/fake
  clock (the reaper's `now` parameter plus an
  injectable `hubStartTime`, per FR-002) advanced
  across the window boundary, asserting the exact
  `Kill` / no-`Kill` outcome — no wall-clock sleeps,
  polls, or short deadlines; verify with
  `TestReapBoundedWindow_NoAutoKillAfterWindowExpiry`
  constructing a stale record past `leanMaxRun` after
  window expiry and asserting no `Kill`
  (`go test -run TestReapBoundedWindow ./internal/dispatch`)

## 3. Non-regression, integration, and docs

- [x] 3.1 Confirm remote herdr probe path and
  explicit `CancelRun` remain ungated — extend
  `internal/dispatch/lean_remote_test.go` with cases
  that a remote record past cap is still probed and an
  explicit cancel still signals regardless of identity;
  verify `go test -run TestLeanRemote -count=1
  ./internal/dispatch` passes without new flake

- [x] 3.2 Run full package suite and quality gate with
  a measurable coverage strategy — `make test && make ci`
  (or `go test -race -shuffle=on ./internal/dispatch`)
  passes; `pidAlive` callers in `dispatch.go:1095,
  2319` keep current behavior and no new timing-
  dependent sleeps are introduced. The ratchet target
  is the coverage floor in `.github/workflows/ci.yml`
  (test job, "Coverage floor" step, ubuntu-latest
  leg): total coverage from
  `go tool cover -func=coverage.out` over the CI test
  profile (`go test -race -shuffle=on` with
  `-coverprofile=coverage.out -covermode=atomic`)
  MUST stay at or above the floor `66.0%` — a
  coverage regression fails that CI leg and therefore
  CI OK; the floor is a ratchet (raise it as coverage
  grows, never lower it to merge). Compute the same
  number locally before pushing. The same workflow's
  advisory Gaze ceilings (max-crapload 250,
  max-gaze-crapload 75) bound new functions' CRAP
  load. P0/P1 sufficiency: every side effect the spec
  names — the kill signal sent or not sent (exact
  signal and target), the record reaching its
  terminal state with its named reason, the state file
  mutated or left unmutated by `saveStateLocked`, the
  `ProcStart` token persisted or left zero, and each
  suppression log line — has at least one exact-result
  assertion in a test from tasks 1.1–2.3

- [x] 3.3 Document the guarantee in the same PR —
  update `README.md` dispatch section and add
  `[Unreleased]` entry in `CHANGELOG.md` describing
  cross-restart identity verification for local lean
  reaping; verify docs build (`make ci` includes lint)
