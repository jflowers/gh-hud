# Proposal

## Why

`gh-hud` judges every opencode run by parsing
`opencode session list --format json` and
`opencode export`. OpenCode v2 changes those
message shapes, so a run on a v2 machine would
be judged wrongly or lost. The fleet is moving
to mixed v1/v2 during wave 1b.

## What Changes

- The dispatcher records the OpenCode major
  version of the machine and user it is talking
  to, and reads it at the point of use. A v1
  user and a v2 user can share a host.
- `rawSession` and `exportedSession` are filled
  from either version, with fixtures captured
  from a real pinned v2 binary.
- These work on v2: finding the dispatched
  session, the final message, the model, usage,
  session errors, the last auto-question result,
  and child sessions. v2 renames the `task` tool
  to `subagent`, which `childSessions` matches
  by name.
- An export in an unknown shape makes the
  outcome unknown, never ok.
- v1 behaviour and fixtures are unchanged.

## Capabilities

### New Capabilities

- `dispatch-opencode-compat`: reading opencode
  sessions and exports from both v1 and v2,
  version detection per machine/user at point
  of use, v2 fixture coverage, and fail-closed
  handling of unknown shapes.

### Modified Capabilities

- None — this is a new parsing compatibility
  capability. Existing dispatch capabilities
  keep their requirements.

## Impact

- `internal/dispatch/dispatch.go` — `rawSession`
  parsing for `session list`, version-aware
  listing, session lookup.
- `internal/dispatch/finish.go` —
  `exportedSession` parsing, `judgeSession`,
  `childSessions` tool-name handling,
  `lastQuestion`, final-message/model/error
  paths, fail-closed on unknown shape.
- `internal/dispatch/usage.go` — usage parsing
  from v2 exports and session tree.
- Fixtures: new `testdata/opencode-v2-*` files
  pinned from a real v2 binary; existing v1
  fixtures unchanged.
- `internal/dispatch/ocversion.go` — reused for
  major-version detection at point of use,
  extended to distinguish per-user/major on a
  shared host.

## Constitution Alignment

- **I. The Owner Decides — PASS.** The change
  alters how runs are parsed and judged; it
  adds no release, merge, or gate decisions,
  and unknown outcomes surface for the owner
  rather than auto-acting.
- **II. Never Lose Work — PASS.** A v2 run is
  no longer misjudged or lost; an unparseable
  session stays visible as unknown instead of
  being discarded.
- **III. Fail Closed, and Say Why — PASS.**
  This is the core of the change: a failed
  version probe or an unknown shape reports
  unknown with its reason, never ok.
- **IV. One Hub, Many Clients — PASS.** All
  parsing stays hub-internal; no proto or API
  field changes, so clients are unaffected.
- **V. Least Access — PASS.** Session ids
  parsed from agent output are validated
  before they reach a command, path, or API
  URL; no new GitHub access is introduced.
- **VI. Tests Prove Behavior — PASS.** Every
  new behaviour carries fixtures from a pinned
  v2 binary and scenarios that fail without
  it; v1 fixtures stay unchanged as a
  regression guard.
