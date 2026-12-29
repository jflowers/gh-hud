# Spec Delta

## Requirement Numbering

- `dispatch-opencode-compat-FR-001` …
  `dispatch-opencode-compat-FR-010` are
  allocated by this change.
- `dispatch-opencode-compat-FR-011` …
  `dispatch-opencode-compat-FR-040` are
  reserved for future changes of this
  capability.
- Sibling capabilities: none — this is a new
  capability.

## Purpose

gh-hud correctly judges opencode runs
regardless of whether the host runs OpenCode
v1 or v2, by detecting the major version at
the point of use and parsing both shapes.

## ADDED Requirements

### Requirement: OpenCode major version is known at point of use

`dispatch-opencode-compat-FR-001`

The dispatcher MUST know the OpenCode major
version for the machine and user it is
talking to, and MUST read it at the point of
use (listing sessions or exporting).
The version cache is keyed by machine and
user principal; an entry older than 5 minutes
is stale. A stale or missing `ocVersion` MUST
be refreshed before the session read. A v1
user and a v2 user sharing a host MUST be
distinguished. A failed or unparseable
version probe MUST fail closed.

#### Scenario: Version read at point of use

- **GIVEN** a host with cached v1 version
- **WHEN** a session operation runs for a
  user whose `opencode --version` now reports
  v2
- **THEN** the dispatcher uses v2 parsing for
  that operation

#### Scenario: Shared host with mixed users

- **GIVEN** a host where user A runs v1 and
  user B runs v2
- **WHEN** the dispatcher lists sessions for
  each user
- **THEN** A's listing is parsed as v1 and B's
  as v2

#### Scenario: Unparseable version fails closed

- **GIVEN** a user whose `opencode --version`
  probe errors or returns output that cannot
  be parsed as a major version
- **WHEN** a session operation runs for that
  user
- **THEN** the operation reports an unknown
  outcome with its reason; no session is
  parsed with a stale version and the run is
  never judged ok

### Requirement: rawSession filled from either version

`dispatch-opencode-compat-FR-002`

`rawSession` MUST be filled from either
OpenCode v1 or v2 `session list --format json`
output. Fixtures MUST be captured from a
real pinned v2 binary; v1 fixtures and
behaviour stay unchanged. The pin and each
fixture's SHA256 MUST be recorded in testdata
metadata, with an integrity test that fails
on drift. A session list in a shape neither
decoder handles MUST fail closed: unknown,
never an empty or partial list treated as
fact.

#### Scenario: v2 session list parses

- **GIVEN** a v2 `session list` fixture
  captured from the pinned binary
- **WHEN** the dispatcher lists sessions
- **THEN** `rawSession` fields `ID`, `Title`,
  `Directory`, `Created`, `Updated` each equal
  the corresponding value in the fixture

#### Scenario: v1 fixtures unchanged

- **GIVEN** existing v1 `session list`
  fixtures
- **WHEN** tests run after this change
- **THEN** all v1 assertions still pass with
  no fixture edits

#### Scenario: Unknown session-list shape fails closed

- **GIVEN** a session list whose shape neither
  the v1 nor the v2 decoder handles
- **WHEN** the dispatcher lists sessions
- **THEN** the operation reports unknown with
  a reason mentioning the unknown shape; no
  session is reported missing or found from
  the unreadable list

### Requirement: exportedSession filled from either version

`dispatch-opencode-compat-FR-003`

`exportedSession` MUST be filled from either
v1 or v2 `opencode export` output. Fixtures
MUST be captured from a real pinned v2 binary.

#### Scenario: v2 export parses

- **GIVEN** a v2 `export` fixture
- **WHEN** `judgeSession` reads it
- **THEN** the fixture decodes without error
  and `judgeSession` returns an outcome whose
  summary equals the fixture's final assistant
  text

### Requirement: Finding the dispatched session works on v2

`dispatch-opencode-compat-FR-004`

The dispatcher MUST find the dispatched
session on both v1 and v2, using the session
list and the dispatch record's title or
session id. Every session id on this path —
the dispatch record's and the list's — MUST
be validated per FR-007 before it reaches a
command, path, or API URL.

#### Scenario: Dispatched session found on v2

- **GIVEN** a v2 host with a dispatched
  session whose title matches the record
- **WHEN** `findSession` runs
- **THEN** it returns that session's id

### Requirement: Final message, model, usage, session errors work on v2

`dispatch-opencode-compat-FR-005`

The dispatcher MUST correctly extract from a
v2 export: the final message (last assistant
text), the model (`providerID`/`modelID`),
usage tokens/cost, and session-level errors
(`info.error`, `finish == "error"`).

#### Scenario: Final message on v2

- **GIVEN** a v2 export whose last assistant
  message holds a text part
- **WHEN** `judgeSession` runs
- **THEN** `outcome.summary` equals that text

#### Scenario: Model on v2

- **GIVEN** a v2 export with
  `providerID`/`modelID` on an assistant
  message
- **WHEN** `judgeSession` runs
- **THEN** `outcome.model` equals the
  fixture's `providerID/modelID`

#### Scenario: Usage on v2

- **GIVEN** a v2 export with token fields
- **WHEN** usage is read
- **THEN** the summed tokens equal the v2
  fixture's expected values

#### Scenario: Session error on v2

- **GIVEN** a v2 export where the last message
  has `finish: "error"` or a non-null `error`
- **WHEN** `judgeSession` runs
- **THEN** the outcome is failed with that
  reason

### Requirement: Last auto-question result works on v2

`dispatch-opencode-compat-FR-006`

`lastQuestion` MUST work on v2 exports.
`humanNeeded` MUST be set when the last
question result carries
`autoQuestion.humanNeeded: true` (v1 today;
v2 when the plugin supports it) OR when a
v2 non-interactive run's question is
cancelled (the tool.execution error shape
the pinned v2 binary produces). The outcome
MUST be failed with `humanNeeded` set, on
both versions.

#### Scenario: Human needed on v2 (metadata)

- **GIVEN** a v2 export whose last question
  part has `autoQuestion.humanNeeded: true`
- **WHEN** `judgeSession` runs
- **THEN** the outcome is failed and
  `humanNeeded` is true

#### Scenario: Cancelled question on v2

- **GIVEN** a v2 export whose question is
  cancelled by the non-interactive run
  (tool.execution error with the
  cancellation message)
- **WHEN** `judgeSession` runs
- **THEN** the outcome is failed and
  `humanNeeded` is true

### Requirement: Child sessions work on v2

`dispatch-opencode-compat-FR-007`

`childSessions` MUST work on v2. v2 renames
the `task` tool to `subagent`; the matcher
MUST accept both names. The sessions are
ordered, deduplicated, and limited as before.
Values from session-list and export JSON that
reach a command, path, or API URL MUST be
validated first; `sessionId` is such a value.
A valid `sessionId` matches the session-id
shape; an invalid id MUST be dropped with the
reason recorded, never passed through.

#### Scenario: Subagent tool name

- **GIVEN** a v2 export with `tool:
  "subagent"` parts carrying `sessionId`
- **WHEN** `childSessions` runs
- **THEN** it returns those session ids in
  order

#### Scenario: v1 task tool still works

- **GIVEN** a v1 export with `tool: "task"`
- **WHEN** `childSessions` runs
- **THEN** it returns those session ids

#### Scenario: Invalid session id is rejected

- **GIVEN** a v2 export whose `subagent` part
  carries a `sessionId` outside the
  `ses_[A-Za-z0-9]+` shape
- **WHEN** `childSessions` runs
- **THEN** that id is not returned, the
  rejection is recorded with its reason, and
  valid ids are still returned in order

### Requirement: Subagent questions propagate on v2

`dispatch-opencode-compat-FR-008`

`subagentQuestions` MUST walk v2 child
sessions (and descendants via `sessionTree`)
for `humanNeeded`, as it does for v1.

#### Scenario: Human needed in v2 subagent

- **GIVEN** a v2 run whose direct export has
  no question, but a child session does
- **WHEN** outcome is judged
- **THEN** the parent outcome is failed with
  `humanNeeded` propagated

### Requirement: Unknown export shape is unknown, never ok

`dispatch-opencode-compat-FR-009`

An export in an unknown shape MUST make the
outcome unknown, never ok. `judgeSession` MUST
return an outcome with BOTH `code == nil` AND
a `reason` recording the unknown shape, and
the run MUST be `RunUnknown` rather than
`RunOK`.

#### Scenario: Unknown shape

- **GIVEN** an export whose messages array is
  in a shape neither v1 nor v2 parser handles
- **WHEN** `judgeSession` runs
- **THEN** the outcome is unknown with a
  reason mentioning unknown shape

### Requirement: v1 behaviour and fixtures unchanged

`dispatch-opencode-compat-FR-010`

All v1 parsing, fixtures, and observable
behaviour MUST remain unchanged after this
change. No v1 fixture file is edited; new
fixtures are additive.

#### Scenario: v1 regression guard

- **GIVEN** the existing v1 fixtures
- **WHEN** the full `internal/dispatch` test
  suite runs
- **THEN** no v1 test changes its expectation

## MODIFIED Requirements

None — `dispatch-opencode-compat` is a new
capability; no existing requirement is
modified by this change.

## REMOVED Requirements

None — no requirement is removed by this
change.
