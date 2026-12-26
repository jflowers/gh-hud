# Spec Delta

## Requirement Numbering

This change allocates `dispatch-lean-lifecycle-FR-001`
through `dispatch-lean-lifecycle-FR-007` for its seven
added requirements. The range
`dispatch-lean-lifecycle-FR-008` through
`dispatch-lean-lifecycle-FR-010` is reserved for future
changes of this capability. No sibling capability
requirements are affected: `openspec/specs` currently
holds only `.gitkeep`.

## Purpose

Guarantees safe lifecycle handling for local lean runs
across hub restarts: identity verification before any
automatic termination and bounded kill-window semantics.

## ADDED Requirements

### Requirement: Local lean record captures verifiable process identity at launch

`dispatch-lean-lifecycle-FR-001`

When the hub starts a local lean run, the persisted
`Record` MUST capture a stable process identity — the
`ProcStart` field (JSON tag `procStart`, omitempty),
carrying the raw process start-time token (on Linux,
the `starttime` ticks from `/proc/<pid>/stat`) — that a
restarted hub can use to confirm the PID still refers
to the same OS process, atomically with the `PID` and
`StartedAt` fields. If identity capture fails at
launch, the hub MUST still record the run, leave
`ProcStart` zero, and log the capture failure with its
reason; FR-003 then governs the record. The
atomic-save failure path is unchanged: a failed
`saveStateLocked` fails dispatch as it does today.

#### Scenario: Identity persisted on dispatchLean

- **WHEN** `dispatchLean` launches a lean run on the
  local hub and records it
- **THEN** the saved `Record` contains `ProcStart`
  alongside `PID` and `StartedAt` in the same
  atomic `saveStateLocked` write

#### Scenario: Existing state without identity still loads

- **WHEN** a restarted hub loads a `state.json` whose
  local lean records lack the new identity field
- **THEN** the records load without error and are
  treated as unverified (FR-003 applies)

#### Scenario: Identity capture fails at launch

- **GIVEN** `dispatchLean` launches a local lean run but
  cannot read the process start-time token
- **WHEN** the record is persisted
- **THEN** the run is recorded with `ProcStart` zero and
  the capture failure is logged with its reason, and
  FR-003 governs the record

#### Scenario: Atomic save failure fails dispatch without mutating state

- **GIVEN** `dispatchLean` records a local lean run and
  the atomic `saveStateLocked` write fails
- **WHEN** the dispatch result and the state file are
  inspected
- **THEN** dispatch fails with the save error and the
  state file is not mutated by the failed write

### Requirement: Reaper verifies identity before automatic kill of stale local lean runs

`dispatch-lean-lifecycle-FR-002`

`reapLeanLocked` MUST NOT issue `Kill(-PID, TERM)` for
a local (`Machine == ""`) non-finished lean record whose
`StartedAt` precedes the current hub incarnation's start
(`hubStartTime`, captured once per hub incarnation when
the `Dispatcher` is constructed — the same point at
which persisted state is loaded — never reset
mid-incarnation, injectable for tests) and whose age
exceeds `leanMaxRun`, unless it has
verified that the PID still belongs to the process
identified at launch. Verification compares the stored
`ProcStart` token against the current one: the
comparison MUST be exact when both values are raw tokens
from the same source (the Linux `starttime`-ticks
case); where a platform's representation forces
conversion (the Darwin `ps -o lstart` case), the
tolerance MUST be at most one unit of the platform's
native start-time granularity — on Linux one clock
tick (10ms at the default `CLK_TCK=100`); on macOS,
the granularity of the start-time source the platform
itself supplies — and never a blanket sub-second
bound; anything wider is a mismatch, and a mismatch
always means no kill. Records launched by the current
incarnation (`StartedAt >= hubStartTime`) are the hub's
own children — `Wait4` is authoritative for them — and
keep the existing cap-kill path unchanged. Incarnation
ownership takes precedence over identity: the cap-kill
applies even when identity capture failed at launch
(`ProcStart` zero, FR-001's fallback), because the hub
spawned the record and owns it — ownership is
established by incarnation, not by the stored token.
FR-003's fail-closed no-kill applies only to
pre-incarnation records (those whose `StartedAt`
precedes `hubStartTime`) whose stored identity is
missing or unverifiable; a same-incarnation record is
never "unverified" under FR-003. The
classification MUST fail closed: it uses the monotonic
clock readings both times carry within one hub process,
and a record whose `StartedAt` lacks a monotonic
reading from this incarnation (for example one loaded
from persisted state) is pre-incarnation.

When verification fails for a pre-incarnation record —
identity mismatch, missing
stored identity, or unreadable current identity — the
reaper MUST NOT signal the PID and MUST treat the PID as
not the record's process: the record falls through to the
normal finish path instead of staying "running" on
`kill(pid,0)` liveness alone. That fall-through MUST
terminate the record: after a restart `Wait4` is
`ECHILD` and the PID is no longer trusted for liveness,
so when an unverified record's process is gone and no
exit file records it, the reaper MUST finish the record
with a terminal state and a named reason — recorded in
the record's finish-error field (`finish_error`, the
same field a finished run whose outcome could not be
read carries), for example "identity unverified after
restart and process gone" — so the record can never
stall as "running" forever. Every suppressed automatic
kill on this path is logged per FR-003's logging
contract.

Before a persisted PID reaches any `Kill(-PID, TERM)`,
any path construction, or any command execution — on the
verification path and the explicit `CancelRun` path alike
— it MUST be validated as the record's own `PID` field:
an integer greater than 1 and at most 4194304 (2^22, the
Linux `pid_max` default; platforms with smaller maxima
never produce larger values themselves). The verification
helpers MUST build filesystem paths with `filepath.Join`
and invoke any command with an argument array, never a
shell. FR-005's exemption covers the identity-verification
gate only, never this sanity validation.

#### Scenario: Verified PID is terminated past cap

- **GIVEN** a local lean record with `StartedAt` older
  than `leanMaxRun` and `PID` 1234 whose current
  process identity matches the stored identity
- **WHEN** the reaper evaluates it after a restart
- **THEN** the system sends `SIGTERM` to its process
  group and proceeds to finish the record when the
  process exits

#### Scenario: PID reuse is not killed

- **GIVEN** a local lean record with `PID` 1234 past
  `leanMaxRun` where the OS has recycled 1234 to an
  unrelated process with a different identity
- **WHEN** the reaper evaluates it after a restart
- **THEN** the system MUST NOT signal PID 1234, MUST
  NOT treat PID 1234 as the record's process for
  liveness, and the record proceeds to the normal
  finish path instead of staying "running"

#### Scenario: Same-incarnation child still caps runs

- **GIVEN** a local lean record whose `StartedAt` is on
  or after `hubStartTime` (the current hub incarnation
  launched it, so the hub is its parent) and whose run
  exceeds `leanMaxRun`
- **WHEN** the reaper evaluates it
- **THEN** the existing cap-kill path proceeds
  unchanged, without cross-restart verification —
  including when identity capture failed and
  `ProcStart` is zero (the child invariant holds;
  incarnation ownership takes precedence over
  identity)

### Requirement: Unverifiable identity fails closed

`dispatch-lean-lifecycle-FR-003`

This requirement governs pre-incarnation records —
those whose `StartedAt` precedes `hubStartTime`;
records of the current incarnation are governed by
FR-002's incarnation-ownership precedence and are
never "unverified" here, even when `ProcStart` is
zero. When the stored identity is absent or the
current process identity cannot be read (for example
the PID is gone, permission denied, or `/proc` is
unreadable), the reaper MUST treat the record as
unverified and MUST NOT kill; the record falls
through to the normal finish path per FR-002 and
terminates per FR-002's terminal-transition rule.
Every suppressed automatic kill MUST be logged
through the dispatcher's existing logger seam —
`Options.Logf`, set at `New` and read via
`Dispatcher.logger()`, the same injectable sink tests
already capture — as a single line of warning class
(a deliberate refusal the owner should see, not a
hard error; the printf-style seam carries no level
argument, so the severity is conveyed by the fixed
message form). The line carries structured fields
naming at least the record id, the `pid`, and the
suppression `reason`, in the fixed form
`dispatch: lean reap suppressed kill:` then
`ref=<ref> runID=<runID> pid=<pid> reason=<reason>`
where `ref` is the record's `owner/repo#N` and
`reason` is exactly one of `identity-mismatch`,
`missing-stored-identity`, `unreadable-identity`, or
`window-expiry` — so the refusal is visible to the
owner and operators can alert on verification
failures by matching the fixed prefix and the
`reason` field (Constitution III). The sink is
injectable in tests: asserting the exact emitted line
is the objective verification of this side effect.

#### Scenario: Missing stored identity

- **GIVEN** a stale local record past `leanMaxRun`
  that has no stored identity (pre-change state)
- **WHEN** the reaper runs after a restart
- **THEN** no signal is sent for that PID, the
  suppression is logged as missing stored identity,
  and the record proceeds to the normal finish path

#### Scenario: PID no longer exists

- **GIVEN** a stale local record past `leanMaxRun`
  whose PID no longer exists on the host
- **WHEN** the reaper checks liveness
- **THEN** it skips the kill branch and proceeds to
  the normal `pidAlive`/`Wait4` finish path

#### Scenario: Process metadata unreadable

- **GIVEN** the OS denies reading the candidate
  process's start-time or equivalent for PID 1234
- **WHEN** verification is attempted
- **THEN** verification fails and no kill is issued

#### Scenario: Unverified record with no process and no exit file finishes

- **GIVEN** a post-restart local record past
  `leanMaxRun` whose verification failed (or whose
  stored identity is missing), whose process is gone
  (`Wait4` `ECHILD`), and for which no exit file
  exists
- **WHEN** the reaper evaluates it
- **THEN** the record is finished with a terminal
  state and a named reason ("identity unverified
  after restart and process gone") recorded as its
  finish error, instead of remaining "running"

### Requirement: Automatic kill is bounded when verification unavailable

`dispatch-lean-lifecycle-FR-004`

This requirement applies only when the platform as a
whole cannot supply process identity; it never
applies to a per-PID read failure, which FR-003
governs, and FR-002/FR-003 take precedence over it.
The platform matrix: on Linux, process identity comes
from `/proc/<pid>/stat` (`starttime`) — the primary
mechanism (FR-002). On containerized hosts (the hub
inside a container), the container's `/proc` is the
same host kernel's seen through the container's PID
namespace, so the same `/proc` mechanism applies
inside the namespace — a PID invisible in the
container's `/proc` is a per-PID read failure
(FR-003 fail-closed), never grounds to treat the
platform as unsupported. On macOS, process identity
comes from the `ps`/`sysctl` start-time source — the
primary mechanism (FR-002). The bounded window below
applies only on platforms where none of these sources
exist (the `proc_other.go` build path).
While the platform is unsupported, the automatic kill
MUST be bounded to at most `min(2 * leanMaxRun,
30 minutes)` after hub start, so a PID that lives past
that window is never automatically killed. The
requirement is satisfied vacuously when verification
is available (FR-002).

#### Scenario: Stale record outside bounded window

- **GIVEN** verification is unavailable and a local
  record is past `leanMaxRun` but hub uptime exceeds
  the bounded kill window
- **WHEN** the reaper evaluates it
- **THEN** it MUST NOT signal the PID

### Requirement: User-initiated cancel is not gated by cross-restart verification

`dispatch-lean-lifecycle-FR-005`

An explicit `CancelRun` for a lean record MUST still
attempt to stop its process group regardless of stored
identity, matching pre-change behavior; the PID sanity
validation in FR-002 still applies on this path —
`CancelRun` is exempt from the identity-verification
gate, not from PID sanity.

#### Scenario: Cancel with recycled PID still attempts stop

- **GIVEN** a user calls `CancelRun` for a lean record
- **WHEN** the cancel path resolves the target process
- **THEN** it proceeds to signal the group without the
  FR-002 gate (user intent is explicit)

### Requirement: Remote and non-lean runs unchanged

`dispatch-lean-lifecycle-FR-006`

The verification gate MUST apply only to local
non-finished lean records whose `Agent != ""` and
`Machine == ""` evaluated past `leanMaxRun`; remote
herdr probe paths and non-lean `pidAlive`-based
liveness checks MUST remain unchanged.

#### Scenario: Remote lean still probed

- **GIVEN** a remote lean record past `leanMaxRun`
- **WHEN** the reaper runs
- **THEN** it follows the herdr probe path, not the
  local identity-verified kill path

### Requirement: State remains additive across versions

`dispatch-lean-lifecycle-FR-007`

The new identity field MUST be optional in the
persisted `Record` JSON so older hubs ignore it and
newer hubs load older state without migration.

#### Scenario: Round-trip with older hub

- **GIVEN** a state file written by a newer hub
  containing the identity field
- **WHEN** an older hub loads it
- **THEN** load succeeds and the unknown field is
  ignored (JSON additive rule)

## MODIFIED Requirements

None. `openspec/specs` holds only `.gitkeep`.

## REMOVED Requirements

None.
