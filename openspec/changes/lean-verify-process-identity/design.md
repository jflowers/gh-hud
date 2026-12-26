# Design

## Context

See `proposal.md` — Why for motivation.

`reapLeanLocked` in `internal/dispatch/lean.go:313`
reaps two kinds of local lean runs: (a) past
`leanMaxRun` it does `Kill(-PID, TERM)` when
`PID > 1`, (b) a hub that restarted mid-run finishes
orphans via `Wait4`+`pidAlive` and `ownLeanLocked`.

`pidAlive` (`dispatch.go:2913`) is `Kill(pid,0)`,
which cannot distinguish PID reuse. After a hard
restart the hub is no longer the parent, so the
`Wait4` is `ECHILD` and liveness collapses to
`pidAlive` alone — the flagged hole
(`internal/dispatch/lean.go:334`, ~282 in the review
snapshot). Tests calling the reaper are in
`internal/dispatch/lean_remote_test.go` (~110, 345)
and the liveness sites at `dispatch.go:1095,2319` and
`tui.go:370`. `Record` (`dispatch.go:165`) persists
`PID`, `StartedAt`, `Log`, `SessionID` etc. via
`saveStateLocked` temp-file+rename.

Platform: hub runs Linux/macOS on owners' machines;
`/proc` exists on Linux, not macOS. No privileged
helper is desired. Remote/herdr lean uses probe
(`probeLean`, `leanState`) and is out of scope.

## Goals / Non-Goals

**Goals:**

- Close the PID-recycle kill/stall hole for local
  lean records after a hard restart.
- Keep the fix additive: older state loads, no config
  knob, no new proto/API.
- Preserve explicit cancel semantics and leave remote
  reaping untouched.

**Non-Goals:**

- Changing how lean is launched (still `Setpgid:true`,
  wrapper `Script`, exit-file), or the `4h` default.
- Remote probe changes; `CancelRun` verification
  gating; TUI mode changes.
- Introducing a daemon, privileged helper, or PID-file
  lock.

## Decisions

### D1 — Persist a verifiable process creation identity
with the record

**Decision**: Add an optional field to `Record`:
`ProcStart uint64` with JSON tag `procStart`
(omitempty), written atomically with `PID` at
`dispatchLean` time. It stores the raw process
start-time token — on Linux the `starttime` ticks from
`/proc/<pid>/stat` field 22 (stored as raw ticks; the
helper converts via `CLK_TCK` and `btime` from
`/proc/stat` when comparing, per the
clock-quantization mitigation below); on macOS the
`ps -o lstart=` / `sysctl kern.proc` start-time
equivalent. Store zero value for pre-change records
(backward compat). If capture fails at launch, the run
is still recorded with zero identity and the failure
logged (FR-001 scenario); FR-003 governs such records.

**Why**: Gives the restarted hub a stable token to
compare against current `/proc/<pid>/stat`. PID alone
is not identity; `(pid, starttime)` is. No extra
privilege; read-only procfs.

**Alternatives**: Store only `StartedAt` wall time
(rejected: wall clock skew, PID reuse within same
wall window). Store full cmdline hash (rejected:
fragile, not stable across reuse). Bound-only fix
with no identity (rejected: still kills unrelated
PGIDs inside the window; violates Fail Closed).

### D2 — Verify before automatic kill; fail closed

**Decision**: In the `past leanMaxRun && PID>1`
branch for local lean records, gate `Kill(-PID,TERM)`
on `verifyPID(rec.PID, rec.ProcStart) == true`.
Verification: when `rec.ProcStart` is non-zero, read
current process start-time for `rec.PID` via OS
helper and compare: exact when both values are raw
tokens from the same source; where a platform's
representation forces conversion, at most one unit of
that platform's native start-time granularity — on
Linux one clock tick (10ms at the default
`CLK_TCK=100`), on macOS the granularity of the
platform's own start-time source (`ps -o lstart` /
`sysctl kern.proc`) — anything wider is a mismatch. If
they match, kill; if they differ, skip kill and do not
treat as alive for termination. Records of the current
incarnation (`StartedAt >= hubStartTime`) keep the
existing cap-kill unchanged — ownership by incarnation
(see Why). For pre-incarnation records, if stored
identity is zero or current identity unreadable,
treat as unverified → no kill.

**Why**: Satisfies FR-002/FR-003 directly. Keeps the
existing `Wait4`+`pidAlive` liveness path for the
orphan-finish case separate; only the kill path is
gated. For same-incarnation children
(`StartedAt >= hubStartTime`) the hub is the parent and
`Wait4` is authoritative, so FR-002's incarnation
precedence applies: the existing cap-kill runs
unchanged even when identity capture failed at launch
(`ProcStart` zero) — ownership is established by
incarnation, not by the stored token. FR-003's
fail-closed no-kill governs only pre-incarnation
records. On verification failure (mismatch, missing,
or unreadable identity) for a pre-incarnation record,
the reaper does not treat the PID as alive for
termination: the record falls through to the normal
finish path, the suppression is logged with its reason
per FR-003's logging contract, and the fall-through
terminates the record — after a restart `Wait4` is
`ECHILD`, so when the process is gone and no exit file
records it, the reaper finishes the record with a named
finish error ("identity unverified after restart and
process gone") rather than letting it stall as running
forever.

**Alternatives**: Kill then verify via `kill(0)`
(rejected: already TOCTOU). Compare PPID (rejected:
parent changes after restart). Use lockfile with PID
(rejected: stale locks, new failure mode).

### D3 — Bounded kill window as fallback when
verification unavailable

**Decision**: When the platform helper reports
"unsupported" (e.g., `/proc` missing and no `ps`
fallback) — platform-wide, never a per-PID read
failure, which D2's fail-closed governs — apply
FR-004: allow automatic kill only within at most
`min(2*leanMaxRun, 30 minutes)` after hub start.
Past that window, never auto-kill even if past
`leanMaxRun`. Hub start time is `time.Now()` captured
once per hub incarnation at `Dispatcher` construction
(the same point at which persisted state is loaded);
a later state load does not reset it.
FR-002/FR-003 take precedence: whenever identity can
be read, the bounded window never applies.

**Why**: Preserves some cleanup on freshly restarted
hubs where the old PID's process is very likely still
the same, without opening the indefinite-kill hole.
Explicit user cancel remains available past the
window.

**Alternatives**: Never kill when unverifiable
(rejected: leaves pre-change records that are truly
stale orphaned forever inside window — acceptable but
less useful). Always kill when past cap regardless
(rejected: reintroduces the bug).

### D4 — Scope guard: local lean only, past cap only

**Decision**: Gate only `r.Machine == "" &&
r.Agent != "" && !finished(r) && now.Sub(StartedAt) >
maxRun && PID>1`. All other reaper branches (remote
probe, `Wait4`/`pidAlive` finish, `PID<=1` guard)
keep current logic.

**Why**: Minimizes blast radius. Remote runs already
probe via SSH (`leanState`); non-lean liveness uses
different invariants. PID 1 guard stays.

### D5 — OS-specific helper split

**Decision**: Add `internal/dispatch/proc.go` with
`verifyPID(pid int, want uint64) (bool, error)` —
`want` is the persisted `ProcStart` token, the same
`uint64` type `Record` stores; there is no separate
identity struct to reconcile between artifacts —
plus build-tagged impls `proc_linux.go` (`/proc`)
and `proc_darwin.go` (`ps`/`sysctl`) and
`proc_other.go` (unsupported → bounded-window path).
Keep `pidAlive` for other call sites. The PID comes
from persisted state (untrusted `state.json`):
validate it before use — integer, `> 1`, within the
OS PID range — build paths with `filepath.Join`, and
invoke `ps` with an argument array (`exec.Command`
with explicit args, never a shell), per the
AGENTS.md validation rule. Tests are hermetic: the
Linux reader takes an injectable procfs root that
tests point at a `t.TempDir()` fixture tree (a
synthetic `<pid>/stat` carrying field 22 plus a
`/proc/stat` with `btime`), the macOS `ps -o lstart`
path runs through an injectable exec stub (a function
the test replaces with a canned `lstart` line), and
`proc_other.go` is a constant — no test reads the
host's real procfs or runs a real `ps`.

**Why**: Isolates platform variance, testable via
interface (`verifyPID` injected in tests). No change
to hot path for remote runs.

## Risks / Trade-offs

- **Procfs read races / permission**: PID may exit
  between `pidAlive` and start-time read, or be
  unreadable (permissions, container).
  → Mitigation: treat unreadable as unverified → no
  kill; rely on exit-file/Wait4 finish path. No
  signal sent on error.

- **Verification cost on the reap path**: each stale
  local record past `leanMaxRun` now costs one small
  procfs file read (Linux `/proc/<pid>/stat`) or one
  `ps`/`sysctl` invocation (macOS) per reap pass —
  bounded by the stale-record count, paid at the
  existing reap cadence, local process metadata only
  (no GitHub budget), and zero added cost for records
  under the cap, remote runs, and non-lean records.
  → Mitigation: accepted as is — the budget is
  negligible and no new polling is introduced.

- **Clock/tick quantization on Linux**: `starttime`
  ticks + `btime` vs `time.Time` equality can be off
  by `CLK_TCK` window.
  → Mitigation: compare ticks directly where possible;
  where conversion is forced, tolerate at most one unit
  of the platform's native start-time granularity (±1
  tick = 10ms on Linux at `CLK_TCK=100`; the macOS
  source's own granularity) — never a blanket 1s
  bound, which is ~100x looser than one Linux tick;
  store ticks not wall time.

- **macOS fallback fragility**: `ps` output parsing
  and `sysctl` availability vary.
  → Mitigation: `proc_darwin.go` best-effort; when it
  fails return unsupported → bounded-window path.

- **Hub clock skew**: `StartedAt` wall time vs boot
  time across reboots.
  → Mitigation: identity is kernel start-time, not
  wall `StartedAt`; `StartedAt` only decides cap
  eligibility, identity decides kill eligibility.

- **Additive state bloat**: extra field per record.
  → Mitigation: small (8–16 bytes JSON), ignored by
  old code (additive rule).

- **Bounded window is per-incarnation**: the FR-004
  window resets at every hub start, so a restart loop
  re-arms it indefinitely.
  → Mitigation: accepted — the window only exists on
  platforms that cannot verify identity at all, and
  explicit `CancelRun` (FR-005, ungated) remains the
  owner's tool for unverified stale records; the
  window is kept short (`min(2*leanMaxRun, 30m)`)
  precisely to limit per-incarnation exposure.

- **Verify→signal TOCTOU**: verification and kill are
  two separate syscalls with no pidfd-style pinning,
  so a PID can exit and be recycled between a
  successful match and the `Kill`, delivering SIGTERM
  to an unrelated group.
  → Mitigation: accepted residual — the window is
  microseconds (the kill is issued immediately after
  the match with no intervening work), orders of
  magnitude below the restart-scale hole this change
  closes; pidfd-style pinning is noted as possible
  future hardening.

## Migration Plan

1. Deploy new hub: loads old `state.json` (missing
   identity → zero value), new records carry identity.
2. No manual migration; no rollback risk beyond losing
   new field on downgrade (old hub ignores it).
3. No flag flip; behavior is unconditional for the
   gated branch.
4. Tests pin both paths before merge; `make ci` gate.

## Open Questions

None. All questions that would change specs, approach,
or task breakdown are resolved above. Platform edge
cases (e.g., PID namespaces, containers) are handled
by the fail-closed fallback and do not alter the spec.
