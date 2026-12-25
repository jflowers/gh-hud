# Spec Delta

## Requirement Numbering

- `mcp-epic-enroll-FR-001` through
  `mcp-epic-enroll-FR-007` are allocated by this
  change.
- `mcp-epic-enroll-FR-008` through
  `mcp-epic-enroll-FR-099` are reserved for future
  requirements of this capability.
- Sibling capabilities: none yet under
  `openspec/specs`; this delta touches no other
  capability.

## Purpose

Let an agent working through the hub's MCP surface
enroll a GitHub issue as a tracked epic, the same way
`gh-hud epic <url>` does, and see its state while
keeping plan approval and gate-clearing with Jay.

## ADDED Requirements

### Requirement: MCP tool enrolls an epic by ref

`mcp-epic-enroll-FR-001`

The system MUST provide an MCP tool named
`hud_epic_enroll` that takes a single field `ref`
containing an epic ref as `owner/repo#N` or a GitHub
issue or PR URL and enrolls it through
`hub.Backend.EnrollEpic`.

#### Scenario: Enroll by owner/repo#N

- **GIVEN** an issue `acme/app#42` exists and is
  readable with the hub's token and is not yet
  enrolled
- **WHEN** the caller invokes `hud_epic_enroll` with
  `{"ref": "acme/app#42"}`
- **THEN** the system enrolls `acme/app#42` and returns
  success with its ref and its current state

#### Scenario: Enroll by URL

- **GIVEN** an issue URL
  `https://github.com/acme/app/issues/42` for the
  same issue
- **WHEN** the caller invokes `hud_epic_enroll` with
  that URL as `ref`
- **THEN** the system enrolls the same epic and
  returns the canonical ref `acme/app#42`

#### Scenario: Tool is unavailable in read-only mode

- **GIVEN** the MCP server was started with
  `-read-only`
- **WHEN** a client lists tools
- **THEN** `hud_epic_enroll` is not advertised

### Requirement: Repeat enrollment is idempotent

`mcp-epic-enroll-FR-002`

Enrolling an epic that is already enrolled MUST change
nothing and MUST return a response that states it was
already enrolled and carries the epic's current state.

#### Scenario: Re-enroll same ref

- **GIVEN** `acme/app#42` is already enrolled
- **WHEN** `hud_epic_enroll` is called with
  `acme/app#42` again
- **THEN** the system returns success with
  `already_enrolled: true`, the canonical ref, and no
  duplicate enrollment is created

#### Scenario: Re-enroll via alternate form

- **GIVEN** `acme/app#42` was enrolled via
  `acme/app#42`
- **WHEN** it is enrolled again via its issue URL
- **THEN** the system treats it as the same epic and
  returns `already_enrolled: true`

### Requirement: Invalid ref is rejected clearly

`mcp-epic-enroll-FR-003`

When `ref` is missing, blank, or not of the form
`owner/repo#N` nor a GitHub issue/PR URL that
`internal/epic.ParseRef` accepts, the tool MUST return
an error that names the supplied value and states the
expected form. A ref that parses but does not identify
an issue (for example a malformed entity type) MUST be
rejected with the same clarity. The ref MUST also be
non-empty, at most 512 characters, and free of control
characters, and URL forms MUST resolve to github.com
exactly as `internal/epic.ParseRef` accepts — the MCP
layer MUST enforce these bounds before any hub call,
mirroring the case-action input bounds
(`specs/001-supervisor-case-actions`).

#### Scenario: Blank ref

- **GIVEN** a call with `{"ref": ""}`
- **WHEN** `hud_epic_enroll` is invoked
- **THEN** it returns an error mentioning the empty
  value and that `owner/repo#N` or an issue URL is
  required

#### Scenario: Not an owner/repo#N nor URL

- **GIVEN** a call with `{"ref": "not-a-ref"}`
- **WHEN** `hud_epic_enroll` is invoked
- **THEN** it returns an error that quotes the
  supplied string and states the expected form

#### Scenario: URL for non-issue entity

- **GIVEN** a URL that `ParseRef` does not accept
  (for example a commit URL)
- **WHEN** `hud_epic_enroll` is invoked with it
- **THEN** it returns a clear error stating the value
  is not an issue ref and what was expected

#### Scenario: Over-long ref

- **GIVEN** a call whose `ref` is longer than 512
  characters
- **WHEN** `hud_epic_enroll` is invoked
- **THEN** it returns an error rejecting the value for
  its length, without calling the hub

#### Scenario: Control characters in ref

- **GIVEN** a call whose `ref` contains a control
  character or newline
- **WHEN** `hud_epic_enroll` is invoked
- **THEN** it returns an error rejecting the value,
  without calling the hub

### Requirement: Rejected and unreadable refs surface clear errors

`mcp-epic-enroll-FR-004`

Every error the hub returns synchronously — a ref
that isn't an issue, a hub that is a follower rather
than the owner of dispatch, or any other refusal
other than "already enrolled" — MUST surface as a
tool error that names the ref or the supplied value,
with nothing enrolled. When the hub's read of the
issue later finds it unreadable with the hub's token
or missing, that failure MUST be visible as the
epic's `error` state carrying the reason — in this
tool's response whenever the state is already known
(a repeat call) and in `hud_status` — without
leaking token material. The tool MUST NOT block
waiting for the read to finish.

#### Scenario: Follower hub refuses

- **GIVEN** the hub behind the MCP server is a
  follower, not the owner of dispatch
- **WHEN** `hud_epic_enroll` is called
- **THEN** it returns the hub's error and no epic is
  enrolled

#### Scenario: Private or missing issue

- **GIVEN** `acme/private#99` is not visible to the
  hub's token and is not yet enrolled
- **WHEN** `hud_epic_enroll` is called with it
- **THEN** it succeeds with `state: "reading"` and no
  plan id, and the read's failure lands as the epic's
  `error` state with the reason, visible in
  `hud_status` and in a later `hud_epic_enroll`
  response

### Requirement: Tool returns post-enroll state

`mcp-epic-enroll-FR-005`

On success the tool MUST return one response shape,
used identically for new and repeat enrollments: the
canonical `ref`, `already_enrolled`, the epic's
current `state` (`reading`, `planned`, `approved`,
`error`, `closed`), `plan_id` when a plan exists, the
epic's `error` detail when its state is `error`, and
`message`, a human-readable summary. The response is
resolved by fetching the hub's snapshot after
enrollment; if that fetch fails or the epic is not in
the snapshot, the tool MUST return an error that
names the ref and says the enrollment succeeded but
its state could not be read, rather than a partial
response. The tool MUST NOT poll or block waiting for
the supervisor to produce a plan.

#### Scenario: New enrollment returns reading

- **GIVEN** `acme/app#43` was just enrolled and the
  supervisor has not yet produced a plan
- **WHEN** `hud_epic_enroll` returns
- **THEN** the response carries `ref: "acme/app#43"`,
  `already_enrolled: false`, `state: "reading"` and no
  plan id

#### Scenario: Re-enroll after plan exists returns plan

- **GIVEN** `acme/app#42` already has a plan with id
  `plan-abc`
- **WHEN** `hud_epic_enroll` is called for it again
- **THEN** the response carries `state: "planned"` (or
  `approved` if approved) and `plan_id: "plan-abc"`

#### Scenario: Already-enrolled success is still success

- **GIVEN** an already-enrolled epic whose planning
  previously errored
- **WHEN** `hud_epic_enroll` is called again
- **THEN** it returns success with `already_enrolled:
  true` and the epic's current `state` and `error`
  detail rather than a tool error

#### Scenario: Snapshot fetch fails after enrolling

- **GIVEN** the hub cannot serve a snapshot after a
  successful enrollment
- **WHEN** `hud_epic_enroll` resolves its response
- **THEN** it returns an error naming the epic ref
  that says the enrollment succeeded but its state
  could not be read, not a partial success

### Requirement: Tool description states the human gate

`mcp-epic-enroll-FR-006`

The `hud_epic_enroll` tool description MUST state that
enrolling only starts planning, that approving the plan
and clearing gates remain with Jay, and that there is
no MCP tool for either.

#### Scenario: Description covers the boundary

- **GIVEN** a client that lists MCP tool descriptions
- **WHEN** it reads `hud_epic_enroll`'s description
- **THEN** the description contains that enrollment
  only starts planning and that approving the plan
  and clearing gates stay with Jay with no MCP tool
  for them

### Requirement: Enrolled epic is visible in hud_status

`mcp-epic-enroll-FR-007`

After a successful enrollment the epic MUST be visible
through `hud_status` in the same call that existing
enrolled epics appear, without an extra step.

#### Scenario: New epic appears in status

- **GIVEN** `acme/app#42` was just enrolled via
  `hud_epic_enroll`
- **WHEN** `hud_status` is called
- **THEN** its `epics` list contains an entry with
  `ref: "acme/app#42"`

## MODIFIED Requirements

None.

## REMOVED Requirements

None — no prior requirements are removed.
