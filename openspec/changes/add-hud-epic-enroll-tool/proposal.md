# Proposal: add-hud-epic-enroll-tool

## Why

Agents working through the `gh-hud` hub today can
read dashboards, runs, cases and the queue over MCP,
but they cannot enroll an epic themselves. Jay must
enroll `owner/repo#N` by hand with
`gh-hud epic <url>` before an agent can help with it.
Exposing enrollment as an MCP tool lets an agent that
discovers an epic issue enroll it directly, keeping the
fast path autonomous while approvals stay with Jay.

## What Changes

- Add MCP tool `hud_epic_enroll` that takes an epic
  ref (`owner/repo#N` or GitHub issue URL) and enrolls
  it, delegating to `hub.Backend.EnrollEpic` the same
  way `gh-hud epic <url>` does.
- Validate the ref with the existing parser
  (`internal/epic.ParseRef`) plus the case-action
  input bounds — non-empty, at most 512 characters,
  free of control characters, github.com-only URLs —
  before any hub call, and surface clear errors when
  the hub refuses synchronously; an unreadable issue
  surfaces later through the epic's `error` state.
- Make re-enrollment idempotent: enrolling an already
  enrolled epic changes nothing and reports that fact.
- Return the epic's state after enrolling: `reading`
  while the supervisor plans, or the plan id, the
  epic's `error` detail when its read failed, and a
  human-readable `message`.
- Keep the tool read-only-safe: when the MCP server
  runs with `-read-only`, the tool is not registered.
- Describe in the tool that enrolling only starts
  planning; approving the plan and clearing gates stay
  with Jay and no MCP tool does either.
- Make the enrolled epic visible in `hud_status` (which
  already lists `snapshot.Epics`) with no extra work.
- Add tests for a new enrollment, a repeat enrollment,
  a bad ref, an over-long and a control-character ref,
  the read-only omission, the follower refusal, the
  snapshot-fetch failure and `hud_status` visibility,
  and extend the MCP contract test to include the new
  tool.

Out of scope:

- Any MCP tool to approve plans, clear gates, merge or
  cut releases.
- Un-enrolling or editing epics through MCP.
- Changing how the supervisor plans (`internal/epic`
  planner).
- Accepting a list of pieces from the caller; pieces
  keep coming from the epic's sub-issues as today.

## Capabilities

### New Capabilities

- `mcp-epic-enroll`: enrolling a GitHub issue as a
  tracked epic through the MCP surface, validating the
  ref, handling idempotency and errors, and returning
  the epic's post-enroll state. This is the durable
  MCP enrollment behavior that can own future
  enrollment-related requirements.

### Modified Capabilities

None — `openspec/specs` has no prior `mcp-epic-enroll`
or `epic` capability; this change establishes the first
under that name.

### Removed Capabilities

None.

## Impact

- **Code**: `cmd/gh-hud/mcp.go` (`newMCPServer`,
  `hubCaller` interface, new tool registration and its
  input/output types, `readOnly` gating, call helper),
  `internal/hub/hub.go` `Backend` (no change needed —
  `EnrollEpic` already exists) and `internal/hub/commands.go`
  (no change), `internal/api/server.go` and `proto/`
  (no change — MCP calls the hub through `hubCaller`,
  not the Connect API). The tool's contract is this
  change's own spec
  (`openspec/changes/add-hud-epic-enroll-tool/specs/mcp-epic-enroll/spec.md`);
  `README.md`'s MCP tool list gains the user-facing
  entry.
- **Tests**: `cmd/gh-hud/mcp_test.go` (new enrollment,
  repeat, bad ref, read-only omitted, `hud_status`
  shows enrolled epic), `internal/hub/hubtest/fake.go`
  already implements `EnrollEpic`.
- **Docs**: `README.md` MCP tool list gains
  `hud_epic_enroll`; `CHANGELOG.md` Unreleased entry.
- **Ops/Security**: No new token scope; the hub's token
  is still the check for readability. The tool validates
  the ref before it reaches the dispatcher and threads
  nameguard where the existing epic path does. No new
  flag or migration.
- **Compatibility**: Additive MCP tool; older clients
  ignore it. The hub wire is unchanged, so an older hub
  without the tool simply does not advertise it.

## Assumptions

- `epic.ParseRef` (and the dispatcher path under
  `EnrollEpic`) is the single source of ref parsing;
  the MCP tool reuses it rather than reimplementing.
- The hub's existing `EnrollEpic` error messages
  already distinguish "isn't an issue URL or
  `owner/repo#N`", "is already enrolled" and
  unreadable/not-found cases; the MCP tool surfaces
  those verbatim with field context.
- The supervisor's planning latency (minutes) is
  acceptable to report as `reading` with a plan id
  only when present; the tool does not poll for the
  plan to appear.
- MCP tool descriptions are user-visible trust signals:
  stating that approval and gate-clearing stay with Jay
  is part of the tool contract, not just docs.

## Constitution Alignment

Assessed against gh-hud's own constitution
(`.specify/memory/constitution.md`, v2.0.0).

### I. The Owner Decides

**Assessment**: PASS — Enrolling only starts planning.
Approving the plan and clearing gates each stay with
Jay, no MCP tool does either, and the tool's
description says so. The agent token gains no decision.

### II. Never Lose Work

**Assessment**: PASS — Enrollment is additive and
idempotent; enrolling again changes nothing. No
checkout, state file or commit is discarded, reset or
overwritten by this change.

### III. Fail Closed, and Say Why

**Assessment**: PASS — Invalid and out-of-bounds refs
are rejected before any hub call; every synchronous
hub refusal surfaces verbatim with the ref; a snapshot
fetch that fails after enrollment returns an error
naming the ref rather than a partial success; an
unreadable issue surfaces through the epic's `error`
state with its reason.

### IV. One Hub, Many Clients

**Assessment**: PASS — The tool is a thin MCP client
over `hub.Backend.EnrollEpic`, the same path
`gh-hud epic <url>` uses. The wire API is unchanged
and the addition is additive, so older clients and
hubs keep working together.

### V. Least Access

**Assessment**: PASS — GitHub access stays behind the
hub's `gh` CLI token; no token material reaches the
tool or its errors. The caller-supplied `ref` is
validated (non-empty, at most 512 characters, no
control characters, github.com-only URLs) before it
reaches a command, path or API URL.

### VI. Tests Prove Behavior

**Assessment**: PASS — Tests cover new enrollment,
repeat enrollment, bad, over-long and
control-character refs, the read-only omission, the
follower refusal, the snapshot-fetch failure and
`hud_status` visibility, all against the fake hub
without network access or timing dependence.
