# Proposal

## Why

PR #657's council review flagged that after a hard hub restart
`reapLeanLocked` trusts `pidAlive` (`kill(pid,0)`) and
`Kill(-pid,TERM)` on stale records past `leanMaxRun`; a
recycled PID can keep a record unfinished forever or SIGTERM an
unrelated process group.

Fixing identity verification before the automatic kill closes
that cross-restart safety hole and stops a long-lived hub from
becoming a confused-deputy for the OS PID space.

## What Changes

- **Verify process identity before automatic kill.** The local
  reaper MUST NOT `Kill(-PID,TERM)` on a stale lean record
  after a restart unless it has confirmed the PID still
  belongs to the same process that was launched. Two
  mechanisms, in strict precedence — they are not
  interchangeable shapes: (a) the primary mechanism,
  wherever the platform supplies process identity (Linux
  `/proc`, macOS `ps`/`sysctl`): store a stable process
  identity at launch and compare it before the kill; and
  (b) a platform-wide fallback, only where the platform
  cannot supply identity at all: bound the automatic kill
  to `min(2*leanMaxRun, 30m)` after hub start and otherwise
  leave the record to external observation/exit-file
  reaping. Per the spec's precedence (FR-002/FR-003 over
  FR-004), whenever identity can be read the bounded window
  never applies, and a per-PID read failure fails closed —
  no kill — rather than falling back to the window.
- **Persist the identity needed to verify.** When a lean
  run starts locally, the record MUST capture whatever the
  chosen verification needs (for example process start
  time / creation time) atomically with the existing
  `PID`/`StartedAt` write so a restarted hub can read it.
- **Scope the fix to the risky path.** Only the automatic
  `past leanMaxRun` branch in `reapLeanLocked` for local
  (`Machine == ""`) non-finished lean records is in scope.
  Explicit `CancelRun` (user-initiated) and remote/herdr
  probe paths keep their current behavior; the change
  MUST NOT weaken them.
- **No new external dependencies.** The verification MUST
  use OS facilities already available to the hub (procfs
  on Linux, `ps`-equivalent or start-time syscall where
  available) or a pure time-window bound, not a new
  daemon or privileged helper.

Not changing: how a lean run is launched, how remote
herdr runs are probed, or the `leanMaxRun` default.
Manual cancellation and normal exit-file reaping stay
as today.

## Capabilities

### New Capabilities

- `dispatch-lean-lifecycle`: hub guarantees around lean
  run lifecycle across restarts — process-identity
  verification before automatic termination, safe reaping
  of orphaned local records, and bounded kill-window
  semantics when verification is unavailable.

### Modified Capabilities

None. `openspec/specs` currently holds only `.gitkeep`;
no existing capability requirement text changes.

### Removed Capabilities

None.

## Impact

- **Code**: `internal/dispatch/lean.go`
  (`reapLeanLocked`, `dispatchLean`, `Record` persistence),
  `internal/dispatch/dispatch.go` (`pidAlive`, `Record`
  struct, state load/save), `internal/dispatch` tests
  (`lean_remote_test.go` lines ~110/345 reaper paths,
  plus new unit tests for identity check), and any
  small OS-specific helper (for example
  `internal/dispatch/proc_linux.go` or equivalent).
- **APIs/Snapshot**: None expected. `Record` gains an
  optional persisted identity field; it is hub-internal
  state, not snapshot/proto. If a field is added it
  MUST be optional/additive per constitution IV.
- **Dependencies/config**: None. No new config knob;
  behavior is unconditional for the risky branch.
- **Docs**: README dispatch section will note the
  cross-restart guarantee in the same PR; CHANGELOG
  `[Unreleased]` entry.

## Constitution Alignment

### I. The Owner Decides

**Assessment**: PASS. No owner-decision gate changes.
The fix only prevents the hub from acting on the wrong
process; owner-initiated cancel/approve/merge paths are
untouched.

### II. Never Lose Work

**Assessment**: PASS. A mis-directed SIGTERM can
destroy unrelated work on the hub host; verifying
identity before the kill directly serves this
principle. State-file durability (temp-file+rename,
0600) is untouched.

### III. Fail Closed, and Say Why

**Assessment**: PASS — this is the principle the fix
serves. Today the hub acts on unconfirmed identity
(PID alone). After, it MUST NOT kill when identity is
unconfirmed; the record stays unfinished with its
reason visible rather than silently killing or
spinning forever.

### IV. One Hub, Many Clients

**Assessment**: PASS. Change is hub-only
(`internal/dispatch`). No client/snapshot/proto
contract change; clients keep working with older hubs.

### V. Least Access

**Assessment**: PASS. Verification reads only local
process metadata (`/proc`, `ps`, or equivalent) for a
PID the hub already owns. No new token handling, no
naming of this tool in `unbound-force`/`zero-dot-force`
orgs.

### VI. Tests Prove Behavior

**Assessment**: PASS. Every new branch (verified kill,
unverified no-kill, expired-window no-kill) MUST have
a test that fails without it, per tasks. Tests run
without network/config/timing dependency.
