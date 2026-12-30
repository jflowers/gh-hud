# Proposal

## Why

Dispatch panes confine agents with
`OPENCODE_PERMISSION` so a v1 agent is
refused outside the checkout. v2 allows
external paths by default and may interpret
that variable differently. Without an
explicit v2 confinement, agents silently lose
their sandbox.

## What Changes

- Detect that v2 is in use on the target
  machine and refuse dispatch when
  confinement cannot be set up, with the
  reason.
- Provide a v2-equivalent of the v1
  `OPENCODE_PERMISSION` confinement so a
  dispatched agent and every subagent it
  starts are denied a path outside the
  checkout. A test against a real v2 binary
  proves the denial.
- Decide for each of v2's new tools — session,
  worktree, `opencode_api`, `execute` — whether
  to allow or deny it, and enforce that.
- Verify `OPENCODE_CONFIG_CONTENT`,
  `OPENCODE_CONFIG_DIR`, and
  `OPENCODE_DISABLE_PROJECT_CONFIG` on v2 for
  dispatch and supervisor runs. Where one no
  longer works, use the v2 equivalent.
- Keep headless runs, TUI runs, attach, and
  transcript opening working on v2.
- Treat a v2 run as finished only when its
  subagents are too, so an idle pane with a
  live background subagent is not closed
  (herdrdev/herdr#4511).

## Capabilities

### New Capabilities

- `dispatch-v2-confinement`: starting,
  confining, and finishing v2 agent panes
  (permission, new-tool allowlist, env/config
  equivalents, headless/TUI/attach/transcript,
  and subagent-aware completion).

### Modified Capabilities

- None — no existing capability's
  requirements change; v1 behaviour is
  preserved.

## Impact

- `internal/dispatch/herdr.go` — pane setup
  exports the v2 permission model and new-tool
  policy, and refuses dispatch when the
  confinement probe fails.
- `internal/dispatch/tui.go` — TUI launch and
  readiness on v2; attach and session export
  paths.
- `internal/dispatch/agentsetup.go` — v2
  equivalents for `OPENCODE_CONFIG_CONTENT`
  and related env, for dispatch and supervisor.
- `internal/dispatch/supervisor_run.go` —
  supervisor runs use the v2 config path when
  on v2.
- `internal/dispatch/finish.go` — headless
  completion gains the v2 subagent-aware
  liveness check (design D6, task 3.2).
- `internal/dispatch/dispatch.go` — the
  dispatch entry check refuses before start
  when confinement cannot be set up (design
  D7, task 4.1).
- `internal/dispatch/ocversion.go` — version
  detection; the per machine+user cache shared
  with `dispatch-opencode-compat` is extended
  into one per machine+user+version cache
  carrying both the version verdict and the
  confinement probe verdict (design D1).
- Tests add a v2 binary fixture and an
  integration probe proving external-path
  denial for agent and subagent. v1 tests
  stay green.

## Documentation Impact

Dispatch on v2 is operator-visible: the
README's dispatch documentation gains a v2
note (confinement probe, refuse-dispatch
reason, new-tool policy) and CHANGELOG.md
  gains an `[Unreleased]` entry, both in the
  same PR as the behavior change (constitution
  Development Workflow). AGENTS.md's
  branch-naming rule gains the `opsx/<name>`
  and `quick/<name>` prefixes alongside
  `fix/<name>` and `feat/<name>`; no other
  AGENTS.md change is needed.

## Constitution Alignment

- **I. The Owner Decides — PASS.** No new
  autonomous decision is added; refusing a
  mis-confined dispatch surfaces the reason
  for the owner.
- **II. Never Lose Work — PASS.** An idle
  pane with a live subagent is not reaped, so
  work is not lost to a premature close, and
  bounded liveness keeps a hung subagent
  from pinning the checkout forever.
- **III. Fail Closed, and Say Why — PASS.**
  This is the change's spine: confinement
  failure refuses dispatch with a reason that
  names the failing step (free of absolute
  host paths), unknown v2 config refuses, and
  an unconfined path is denied rather than
  allowed.
- **IV. One Hub, Many Clients — PASS.** All
  v2 dispatch behaviour stays in the hub;
  clients keep reading snapshots and sending
  commands, with no API field changes.
- **V. Least Access — PASS.** The v2
  permission export restricts the agent to
  the checkout, the v2 TUI/headless server
  preserves v1's authenticated, non-widened
  binding, config content is written 0600
  and never logged, and the pinned binary is
  checksum-verified before it runs.
- **VI. Tests Prove Behavior — PASS.** A real
  pinned v2 binary proves agent and subagent
  denial, tool-policy enforcement,
  refuse-dispatch failure paths, and
  subagent-aware completion; v1 tests stay
  green and untouched.

## Content Coverage

Deferred to the epic level: this slice of
epic #1105 intentionally carries no standalone
blog or tutorial; the epic's migration story
owns the content opportunity.
