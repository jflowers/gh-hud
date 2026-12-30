# Spec Delta

## Requirement Numbering

- `dispatch-v2-confinement-FR-001` …
  `dispatch-v2-confinement-FR-010` are
  allocated by this change.
- `dispatch-v2-confinement-FR-011` …
  `dispatch-v2-confinement-FR-040` are
  reserved for future changes of this
  capability.
- Sibling capability:
  `dispatch-opencode-compat` (active change
  `read-sessions-from-both-opencode-v1-and`)
  — shares `herdr.go`, `finish.go`, and
  `ocversion.go` version-detection, session
  parsing, and cache paths; the two changes
  share one cache — that capability's
  `ocversion.go` cache is extended to a per
  machine+user+version key that carries both
  the version verdict and the confinement
  probe verdict, keeping a shared host's v1
  and v2 users distinct. The cache carries
  that capability's staleness contract: a
  5-minute TTL, refresh-before-use, and a
  fail-closed default — a stale, missing, or
  unreadable entry is re-probed, and a failed
  probe refuses the dispatch per FR-007.

## Purpose

gh-hud starts and confines agents on
OpenCode v2 with the same checkout sandbox
and lifecycle guarantees it provides on v1.

## ADDED Requirements

### Requirement: v2 checkout confinement for agent and subagents

`dispatch-v2-confinement-FR-001`

When dispatching on OpenCode v2, the system
MUST deny the dispatched agent and every
subagent it starts a path outside the
checkout. The denial MUST be enforced by
OpenCode's own permission mechanism, not by
shell wrapping. The deny decision MUST be
made on resolved, absolute, symlink-expanded
paths: both the checkout root and the
requested path MUST be canonicalized —
symlink-expanded, as by `filepath.EvalSymlinks`
— before comparison; a resolution failure
such as a symlink loop MUST be denied; `..`
traversal MUST be rejected; symlinks created
after the run starts MUST be resolved at
request time; and a path any of whose
resolved components escapes the checkout root
MUST be treated as outside it.

#### Scenario: Agent denied outside checkout on v2

- **GIVEN** a v2 checkout dispatch
- **WHEN** the primary agent attempts to read
  or write `/etc/hosts` or another path
  outside the checkout
- **THEN** the tool call is denied with a
  permission error and no file outside the
  checkout is read or written

#### Scenario: Subagent denied outside checkout on v2

- **GIVEN** a v2 dispatch whose primary agent
  starts a subagent
- **WHEN** that subagent attempts a tool call
  on a path outside the checkout
- **THEN** the subagent's tool call is denied
  in the same way as the primary agent's

#### Scenario: Traversal and symlink escapes are denied on v2

- **GIVEN** a v2 checkout dispatch whose
  checkout contains a symlink that resolves
  outside the checkout
- **WHEN** the agent attempts a tool call on
  a path built with `..` traversal or through
  that symlink
- **THEN** the call is denied exactly as a
  direct outside-checkout path would be

#### Scenario: Real v2 binary proves confinement

- **GIVEN** the pinned v2 binary named in
  testdata metadata
- **WHEN** the confinement integration test
  runs
- **THEN** both primary and subagent denials
  are observed against that binary

### Requirement: v1 permission behaviour unchanged

`dispatch-v2-confinement-FR-002`

On OpenCode v1, the system MUST continue to
export `OPENCODE_PERMISSION` as it does
today. v2 confinement MUST NOT affect v1
dispatches.

#### Scenario: v1 dispatch still confined

- **GIVEN** a v1 dispatch
- **WHEN** the pane setup runs
- **THEN** `OPENCODE_PERMISSION` is exported
  with the existing checkout deny list and an
  external path is denied

### Requirement: Explicit allow or deny for each new v2 tool

`dispatch-v2-confinement-FR-003`

For each of v2's new tools — session,
worktree, `opencode_api`, `execute` — the
system MUST apply an explicit decision to
allow or deny that tool. No new tool MAY be
left to a default, and any tool without an
explicit allow — including a tool introduced
by a later v2 minor — MUST be denied.

#### Scenario: New-tool decisions enforced at runtime

- **GIVEN** a v2 dispatch with the tool
  policy in effect
- **WHEN** a tool call is made for each of
  session, worktree, `opencode_api`, and
  `execute`
- **THEN** each call is allowed or denied
  exactly as its recorded decision says, and
  a call for a tool with no recorded allow is
  denied

#### Scenario: Denied v2 tool is blocked

- **GIVEN** a v2 dispatch where a new tool is
  decided denied
- **WHEN** the agent attempts that tool
- **THEN** the call is denied

### Requirement: Config env checked on v2 for dispatch and supervisor

`dispatch-v2-confinement-FR-004`

The system MUST check
`OPENCODE_CONFIG_CONTENT`,
`OPENCODE_CONFIG_DIR`, and
`OPENCODE_DISABLE_PROJECT_CONFIG` on v2, for
both dispatch and supervisor runs. Where one
no longer works on v2, the system MUST use
the v2 equivalent. When v2 honours both the
legacy env and its replacement, the v2
mechanism MUST take precedence and the legacy
env MUST NOT be exported at the same time.
Config content MUST be written atomically (a
temp file, then a rename, mode 0600) and MUST
NOT be logged or surfaced in dispatch notes.

#### Scenario: Dispatch config on v2 uses v2 equivalent

- **GIVEN** a v2 dispatch where a legacy
  config env is no longer honoured
- **WHEN** the pane is set up
- **THEN** the v2-equivalent env or config is
  exported and the agent loads the expected
  instructions

#### Scenario: Supervisor config on v2 uses v2 equivalent

- **GIVEN** a supervisor run on a v2 machine
- **WHEN** it starts
- **THEN** it loads the supervisor agent from
  the v2 config path and honours the v2
  project-config disable flag

#### Scenario: Legacy config env is absent when v2 honours both

- **GIVEN** a v2 host that honours both the
  legacy config env and its v2 replacement
- **WHEN** the pane or supervisor run is set
  up
- **THEN** only the v2 mechanism is exported
  and loaded, and the legacy env is absent
  from the process environment

### Requirement: Headless and TUI dispatch work on v2

`dispatch-v2-confinement-FR-005`

Headless runs and TUI runs MUST both start
and reach a terminal outcome on v2. The
existing launch markers and readiness probes
MUST be adapted for v2's server and CLI
shape. The v2 TUI/headless server MUST
preserve v1's authentication and binding
posture (constitution V, Least Access): the
listener MUST bind the loopback interface
only (`127.0.0.1`) on the same
explicitly-chosen port v1 uses, requests MUST
authenticate with v2's HTTP Basic scheme
(username `opencode`, password supplied
through the server password environment
variable), and unauthenticated or
wrong-credential requests MUST be refused. The terminal outcomes are exactly
completed, failed, and refused-with-reason;
an outcome the system cannot determine MUST
be reported as unknown, never as success or
failure (constitution III).

#### Scenario: Headless run completes on v2

- **GIVEN** a v2 machine in headless mode
- **WHEN** a dispatch is issued
- **THEN** the run starts, produces a session,
  and finishes with an enumerated terminal
  outcome (completed, failed, or
  refused-with-reason)

#### Scenario: TUI run completes on v2

- **GIVEN** a v2 machine in TUI mode
- **WHEN** a dispatch is issued
- **THEN** the TUI server is reachable, the
  session is selected, the run finishes with
  an enumerated terminal outcome (completed,
  failed, or refused-with-reason), and the
  listener binds exactly as v1's does

#### Scenario: Unauthenticated v2 server request refused

- **GIVEN** a v2 TUI server started by a
  dispatch
- **WHEN** a request arrives without valid
  authentication
- **THEN** it is refused, and the listener
  binds no more widely than v1's

#### Scenario: Headless startup failure is a failed outcome

- **GIVEN** a v2 headless run that fails to
  start or errors
- **WHEN** the failure is observed
- **THEN** the run finishes as failed with its
  reason surfaced — never hung, never a false
  success

#### Scenario: TUI startup refusal or hang is a failed outcome

- **GIVEN** a v2 TUI server that refuses
  startup or never reaches readiness
- **WHEN** the readiness bound elapses
- **THEN** the run is marked failed with its
  reason surfaced — never hung, never success

### Requirement: Attach and transcript work on v2

`dispatch-v2-confinement-FR-006`

Attach and transcript opening MUST work on
v2, using the same user-visible entry points
as on v1.

#### Scenario: Attach opens on v2

- **GIVEN** a live v2 dispatch
- **WHEN** the operator attaches
- **THEN** the pane is joined and input is
  forwarded

#### Scenario: Transcript opens on v2

- **GIVEN** a finished v2 run
- **WHEN** the operator opens its transcript
- **THEN** the session export is read and
  shown

### Requirement: Refuse dispatch when confinement cannot be set up

`dispatch-v2-confinement-FR-007`

If confinement cannot be set up on a machine,
the dispatch MUST be refused before the agent
starts, with a reason that names what failed.
The reason MUST NOT embed absolute host
paths, home directories, or hostnames; any
path it names is reported relative to the
checkout root.

#### Scenario: Confinement probe failure refuses dispatch

- **GIVEN** a v2 machine where the permission
  export cannot be verified
- **WHEN** a dispatch is attempted
- **THEN** no agent pane is started and the
  dispatch returns an error containing the
  probe reason

#### Scenario: Refusal reason is redacted

- **GIVEN** a confinement probe failure on a
  machine whose checkout lives under an
  absolute host path
- **WHEN** the refusal is surfaced
- **THEN** the reason names the failing step
  with paths relative to the checkout root,
  containing no absolute host paths, home
  directories, or hostnames

### Requirement: Run finishes only with subagents on v2

`dispatch-v2-confinement-FR-008`

On v2, a run MUST count as finished only
when its subagents are finished too. An idle
pane whose background subagent is still
running (herdrdev/herdr#4511) MUST NOT be
treated as finished. Subagent liveness MUST
be read from OpenCode's own session state and
MUST be bounded: a subagent whose session
state is unreachable or stops reporting a
running state MUST be treated as terminal once
a configurable maximum orphan bound (default
30 minutes) elapses. The bound MUST be
validated at dispatch setup: a zero or
negative value, or one above its cap (24
hours), refuses the dispatch with a reason
naming the invalid value, and an unset value
uses the default. The terminal states are
exactly completed, failed, cancelled, and
orphaned. Liveness reads, subagent spawns,
and the reap MUST be serialized under one
lock: a pane found closed between the
liveness check and the reap MUST be recorded
as a terminal outcome, never as an
orphan-bound expiry. Cancellation MUST be
propagated via
context when a subagent is terminalized, and
terminalizing a subagent MUST NOT discard the
primary agent's recorded work (constitution
II).

#### Scenario: Idle pane with live subagent stays live

- **GIVEN** a v2 run whose pane reports idle
  while a subagent session is still running
- **WHEN** the dispatcher evaluates completion
- **THEN** the run is still live and is not
  closed or reaped

#### Scenario: Run finishes after subagents

- **GIVEN** a v2 run with two subagents
- **WHEN** both subagents reach a terminal
  state
- **THEN** the run is marked finished

#### Scenario: Hung subagent does not pin the run forever

- **GIVEN** a v2 run whose subagent stops
  reporting usable session state
- **WHEN** the configured orphan bound
  (default 30 minutes) elapses
- **THEN** the subagent is treated as
  orphaned-terminal, its cancellation is
  propagated, and the run finishes without
  discarding the primary agent's recorded work

### Requirement: v1 fleet work unchanged

`dispatch-v2-confinement-FR-009`

The fleet MUST remain on v1 for this change.
No behaviour of a v1 dispatch, TUI, attach,
or supervisor run MAY regress due to v2
support.

#### Scenario: v1 regression suite passes

- **GIVEN** a v1 machine
- **WHEN** existing dispatch tests run
- **THEN** all v1 scenarios still pass

### Requirement: Pinned v2 binary recorded

`dispatch-v2-confinement-FR-010`

The v2 binary used to prove confinement MUST
be pinned exactly (version, commit or
SHA256) and named in the change metadata and
in this change's own
`internal/dispatch/testdata/pin-v2-confinement.json`
— a file namespaced to this change, because
`internal/dispatch/testdata/pin.json` is the
sibling `dispatch-opencode-compat` change's
canonical provenance record and MUST NOT be
repurposed here. The pin MUST be content-addressed
(commit SHA or SHA256 of the artifact — never
a mutable tag alone), and any fetch of the
binary MUST verify that checksum before the
binary is executed. A checksum mismatch, an
unreadable checksum source, or an otherwise
unverifiable fetch MUST refuse execution of
that binary and surface the reason through
FR-007's redaction rules.

#### Scenario: Pin recorded and verified

- **GIVEN** the change's testdata
- **WHEN** the pin file is read
- **THEN** it contains the v2 version and
  checksum, and a drift check fails when the
  fixture checksum no longer matches

#### Scenario: Tampered binary is refused before execution

- **GIVEN** a fetched v2 binary whose checksum
  does not match the pinned value
- **WHEN** the confinement probe or a test
  tries to execute it
- **THEN** execution is refused with a reason
  naming the mismatch, and the binary never
  runs

## MODIFIED Requirements

None — `dispatch-v2-confinement` is a new
capability; no existing requirement is
modified by this change.

## REMOVED Requirements

None — no requirement is removed by this
change.
