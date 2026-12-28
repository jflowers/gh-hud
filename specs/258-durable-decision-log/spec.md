# Feature Specification: Durable Decision Log

**Feature Branch**: `258-durable-decision-log`

**Created**: 2026-12-28

**Status**: Draft

**Input**: User description: "Keep a durable record of
every decision (issue #1032, part of epic
jflowers/gh-hud#1029) — pruneDecisions and superviseRuns
delete the record when a case closes or its facts change."

**Origin**: GitHub issue #1032
(https://github.com/jflowers/gh-hud/issues/1032), part of
epic jflowers/gh-hud#1029 "Let a council settle routine
supervisor decisions" — traceable reference for all
requirements below. This spec covers only #1032; the epic's
other pieces are separate runs and its body is not edited
here.

**Change name**: durable-decision-log

## User Scenarios & Testing *(mandatory)*

### User Story 1 — History Survives Case Close
(Priority: P1)

As an owner reviewing past supervisor activity, I want
every decision the supervisor proposed or gh-hud applied
to remain readable after its case closes or its facts
change, so that I can audit what was decided and why.

**Why this priority**: This is the core defect:
`pruneDecisions` and `superviseRuns` delete the only
record. Without durability, there is no history to list.

**Independent Test**: Can be fully tested by opening a
case, letting the supervisor propose, approving it, then
closing the case and verifying the historical record
still lists that decision with its original facts.

**Acceptance Scenarios**:

1. **Given** a case `shared_failure|acme/app|ci` with
   facts `prs=[40,41]` and a pending proposal, **When**
   the case closes (those PRs no longer share the
   failure), **Then** the live `cases.json` MUST no
   longer show the case but the decision history MUST
   still contain its record.

2. **Given** a proposal whose facts were `prs=[40]`
   on `base_oid=abc` and the case's `base_oid` later
   moves to `def`, **When** `superviseRuns` drops the
   live proposal for the changed facts, **Then** the
   history MUST retain the earlier record with the
   original facts.

3. **Given** a history with at least one record, **When**
   the hub restarts, **Then** the history MUST be
   readable with the same entries as before the restart.

---

### User Story 2 — Owner Verdict Is Recorded
(Priority: P1)

As an owner, I want my approval, rejection, or different
choice to be recorded against the supervisor's proposal
so that the history shows who settled the case and how.

**Why this priority**: Settling is the owner's authority
per Principle I. The log is incomplete without the
owner's action.

**Independent Test**: Can be tested by approving one
proposal and rejecting another, then verifying each
history entry records the owner's verdict and the
resulting applied decision.

**Acceptance Scenarios**:

1. **Given** a pending proposal `p-1` for case `C`,
   **When** the owner approves `p-1`, **Then** the
   history entry for `C` MUST record `settled_by="owner"`
   and `settlement="approved"` with the owner's
   identity.

2. **Given** a pending proposal `p-2`, **When** the owner
   rejects it, **Then** history MUST record
   `settled_by="owner"` and `settlement="rejected"` and
   MUST NOT record an applied decision for that proposal.

3. **Given** a pending proposal `p-3` proposing
   `escalate` with summary `S`, **When** the owner
   instead applies a different decision (for example
   `link_fix` to another PR), **Then** history MUST
   record the proposal, the owner's different choice,
   and `settled_by="owner"` with
   `settlement="different_choice"`.

---

### User Story 3 — Browse and Filter Decisions
(Priority: P1)

As an owner or an agent with read access, I want to list
and filter the decision history from the CLI and from
MCP so that I can find cases by repo, time, or outcome.

**Why this priority**: The "Done when" explicitly
requires `gh-hud decisions` and a read-only
`hud_decisions` MCP tool.

**Independent Test**: Can be tested by creating several
history entries across repos and dates, then running the
CLI and MCP tool with filters and verifying only
matching entries return.

**Acceptance Scenarios**:

1. **Given** history contains entries for `acme/app`
   and `acme/lib`, **When** the user runs
   `gh-hud decisions --repo acme/app`, **Then** the
   output MUST contain only entries for `acme/app`.

2. **Given** history with entries from the last 200 days,
   **When** the user runs `gh-hud decisions --since 7d`,
   **Then** only entries whose decided time is within
   the last 7 days MUST be returned.

3. **Given** the MCP tool `hud_decisions` is called with
   `case_id=shared_failure|acme/app|ci`, **When** the
   hub answers, **Then** it MUST return only entries for
   that case, in reverse chronological order, without
   requiring authentication beyond the existing MCP
   read path.

4. **Given** no history entries match the filter, **When**
   the CLI or MCP tool is called, **Then** each MUST
   return an empty list with no error.

---

### User Story 4 — Outcome Becomes Visible Later
(Priority: P2)

As an owner, I want a decision's later outcome to appear
where gh-hud can observe it (for example the check that
was failing now passes) so that I can see whether the
decision worked.

**Why this priority**: The spec requires recording the
later outcome where gh-hud can see it. It is not the
primary read path but closes the loop.

**Independent Test**: Can be tested by applying a
`link_fix` decision for a failing check, merging the fix
PR, and verifying the history entry later shows
`outcome="check_passed"` for that check.

**Acceptance Scenarios**:

1. **Given** a history entry for case
   `shared_failure|acme/app|lint` whose applied decision
   was `link_fix fix_pr=42`, **When** `acme/app#42`
   merges and `lint` passes on main, **Then** the entry
   MUST be updated to record `outcome="check_passed"`
   with the observed timestamp.

2. **Given** an entry whose outcome is already
   `check_passed`, **When** the case reopens for the
   same check, **Then** the original entry MUST keep
   its outcome and a new entry MUST be created for the
   new case.

3. **Given** a decision whose outcome gh-hud cannot yet
   observe, **When** the entry is read, **Then**
   `outcome` MUST be `unknown` or absent, never a
   fabricated success or failure.

---

### User Story 5 — Retention and Redaction
(Priority: P2)

As an owner, I want the log kept for 180 days and any
secrets redacted the same way transcripts redact them,
so that history does not leak credentials or grow
without bound.

**Why this priority**: Both are explicit "Done when"
constraints and touch Principle V (Least Access).

**Independent Test**: Can be tested by inserting an
entry dated 181 days ago and verifying it is no longer
returned, and by seeding a case brief containing a
secret pattern and verifying the stored log shows the
redacted form.

**Acceptance Scenarios**:

1. **Given** a history entry whose decided time is
   `now - 181d`, **When** any list operation runs,
   **Then** the entry MUST NOT be returned and MAY be
   pruned from storage.

2. **Given** an entry with `decided=now - 180d`,
   **When** listing, **Then** it MUST still be
   returned (180 days is inclusive).

3. **Given** a brief or opinion text containing a
   string that the transcript redactor treats as a
   secret, **When** the entry is stored, **Then** the
   stored text MUST contain the redacted form, never
   the raw secret, and reads MUST return the redacted
   form.

### Edge Cases

- What happens when the same case id reopens after
  closing — is it a new history entry or an update to
  the prior one?
- How does the system handle a history file that is
  truncated or contains a partially written JSON record
  after a crash?
- What happens when the hub's clock moves backward
  between two decision writes?
- How does filtering behave when the caller supplies
  both `repo` and `case_id` that disagree?
- What happens when `gh-hud decisions` is run while
  the hub is the follower (it does not own dispatch)?
- How does the MCP tool handle an unauthenticated
  caller that can read other snapshots but must not
  write decisions?
- What happens when a run ID linked from a decision
  no longer exists in `Snapshot.runs` (retention)?
- How does redaction handle a secret that appears
  across a chunk boundary in a long brief?

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: The system MUST maintain an append-only
  decision log that survives case close and fact
  changes; `pruneDecisions` and `superviseRuns` MUST
  NOT delete entries from this log when they drop live
  cases, decisions, or proposals.

- **FR-002**: Each log entry MUST record the case
  identifier, the case facts as observed at decision
  time (`prs`, `on_base`, `base_oid`, and `stamp` where
  applicable), and the brief that was given to the
  supervisor/council.

- **FR-003**: Each log entry MUST record the proposal
  as emitted (including `options`/`summary` and, where
  present, `actions`), and for a council case each
  opinion with its model identifier.

- **FR-004**: Each log entry MUST record who settled the
  case: `owner`, `council`, or `rule`; for `owner` it
  MUST also record the owner's decision of `approved`,
  `rejected`, or `different_choice` against the proposal.

- **FR-005**: Each log entry MUST record what was
  applied (the `Decision` that was accepted, if any), or
  explicitly record that nothing was applied.

- **FR-006**: Each log entry MUST link run details by
  run ID only; it MUST NOT copy the `Epic`, `Pipeline`,
  `Prompt`, or `PieceVerdict` fields that belong on the
  run's `Record` (as planned in `lean-epic-runner`
  #1011).

- **FR-007**: Each log entry MUST be created at the
  moment a decision is settled (approved, rejected,
  applied by rule/council, or owner overrides with a
  different choice); intermediate supervisor retries
  MUST NOT create history entries.

- **FR-008**: The system MUST update an existing entry's
  outcome when gh-hud can later observe it (for example
  the check now passes after a fix); the outcome field
  MUST be `unknown` until observed and MUST never be
  guessed.

- **FR-009**: The system MUST keep entries for 180 days
  after their decided time; entries older than 180 days
  MUST NOT be returned and MAY be deleted. The 180-day
  window is inclusive at the boundary.

- **FR-010**: The system MUST redact secrets in every
  field that may carry untrusted text (case brief,
  proposal text, opinions, summary, options) using the
  same redactor that transcripts use; raw secrets MUST
  NOT be written to disk.

- **FR-011**: The system MUST expose a CLI command
  `gh-hud decisions` that lists entries with filters for
  at minimum `repo`, `case_id`, `since`, and `until`,
  defaulting to newest first and honoring the 180-day
  window.

- **FR-012**: The system MUST expose a read-only MCP
  tool `hud_decisions` that lists and filters the log
  with the same filter semantics as the CLI; the tool
  MUST NOT offer any write operation.

- **FR-013**: The system MUST store the log in the
  hub's state directory (`StateDir`) as an additive
  file (for example `decisions-log.jsonl`); writes MUST
  be durable across restarts and MUST use the atomic
  file discipline where a rewrite is needed (temp file
  then rename, mode 0600).

- **FR-014**: The Hub API MUST expose a read-only RPC
  (for example `ListDecisions`) that the CLI and MCP
  tool call; existing proto fields MUST NOT be
  repurposed and clients of a different version MUST
  remain compatible (additive only).

- **FR-015**: The system MUST handle a corrupted or
  partially written log file without losing unrelated
  entries: unreadable records MUST be skipped with a
  visible warning, and the next valid write MUST NOT
  overwrite prior valid entries.

### Key Entities *(include if feature involves data)*

- **Decision Log Entry**: An immutable record of one
  settled case. Attributes: id (unique), `case` id,
  `facts` (prs, on_base, base_oid, stamp), `brief`,
  `proposal` (summary, options, actions), `opinions[]`
  (model + text), `settled_by` (owner|council|rule),
  `settlement` (approved|rejected|different_choice|
  applied), `applied` (Decision or nil), `run_ids[]`,
  `outcome` (unknown|check_passed|other observed),
  `decided_at`, `observed_at`.

- **Opinion**: One council member's or supervisor's
  judgment. Attributes: model identifier, text, and
  timestamp; stored as part of an entry, not
  separately.

- **Run Link**: A reference to a run's `Record` by its
  ID. Attributes: `run_id` only; all other run fields
  (`Epic`, `Pipeline`, `Prompt`, `PieceVerdict`)
  remain on the run itself.

- **Filter**: Criteria for listing. Attributes: `repo`,
  `case_id`, `since`, `until`, `settled_by`,
  `outcome`, `limit`, `offset`.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: After a case closes, its history record
  is still listable: 100% of settled cases remain
  retrievable until 180 days after decision.

- **SC-002**: Owner actions are traceable: every
  approved, rejected, or overridden proposal is
  recorded with `settled_by=owner` and the specific
  settlement value, verifiable from CLI and MCP.

- **SC-003**: Council and rule settlements are
  distinguishable: entries settled by `council` and by
  `rule` each carry their `settled_by` value and the
  applied decision where one was applied.

- **SC-004**: Users can find what they need quickly:
  filtered `gh-hud decisions` and `hud_decisions` calls
  return only matching entries and complete in under
  2 seconds for a log of 10,000 entries.

- **SC-005**: Secrets do not leak: stored log bytes
  contain no secret that the transcript redactor would
  redact; automated check confirms no raw secret in
  stored fixtures.

- **SC-006**: Run linkage is not duplicated: no log
  entry stores `Epic`, `Pipeline`, `Prompt`, or
  `PieceVerdict` inline; a check that the log's JSON
  keys exclude those four names passes.

- **SC-007**: Outcome visibility: within one hub refresh
  cycle after a fix merges and its check passes, the
  corresponding entry's `outcome` reflects the observed
  result where gh-hud could see it.

- **SC-008**: Retention is enforced: no entry older
  than 180 days is returned by any list path; storage
  does not grow without bound over repeated runs.

## Assumptions

- The council settling mechanism already exists or will
  exist as part of epic #1029's other pieces; this spec
  only requires that whoever settles (owner, council,
  or rule) is recorded, not how the council decides.

- The lean-epic-runner (#1011) `Record` with `Epic`,
  `Pipeline`, `Prompt`, `PieceVerdict` is the
  authoritative store for those fields; this log
  intentionally links by `run_id` to avoid a second
  copy.

- Secrets redaction can reuse the existing transcript
  redactor verbatim; no new secret patterns are
  introduced by this feature.

- The state directory (`StateDir`) is the correct place
  for the log; the follower's read path can serve the
  log via the hub's API even when it does not own
  dispatch, matching existing `Snapshot` follower
  behavior.

- The 180-day window applies to decided time, not to
  observed outcome time; outcome updates do not extend
  retention.

- Filtering by `since`/`until` uses the entry's
  `decided_at` timestamp unless otherwise stated in the
  plan.

- Concurrent writes to the append-only file are
  serialized by the existing dispatcher mutex; no new
  locking primitive is assumed beyond that.

- Out-of-scope pieces of epic #1029 (council
  invocation, proposal generation) are not implemented
  here; their absence does not block this log.

## Dependencies

- Supervisor and case infrastructure (`cases.json`,
  `decisions.json`, `proposals.json`, `superviseRuns`)
  continues to operate as today; this log is additive.

- Hub authentication and MCP transport as used by
  existing read-only tools; no new auth mechanism.

- Transcript redactor utility used for secret
  redaction in lean/run transcripts.

- Proto generation pipeline (`make proto`,
  `make proto-breaking`) for the additive RPC.

## Out of Scope

- Changing how the council or rules decide; this
  feature only records the outcome of that decision.

- Editing epic jflowers/gh-hud#1029's body to mark
  progress — explicitly forbidden per instructions.

- Adding `Epic`, `Pipeline`, `Prompt`, or `PieceVerdict`
  to the decision log; those stay on the run's Record.

- Write operations from the MCP tool; `hud_decisions`
  is read-only.

- Notification or alerting on new decisions; existing
  event mechanisms are unchanged.

## Documentation Impact

- **README**: New `gh-hud decisions` usage under the
  existing CLI reference; note the 180-day retention
  and redaction behavior.

- **CHANGELOG**: Entry under `[Unreleased]` describing
  the durable log, the new CLI command, and the new
  MCP tool.

- **MCP docs**: `hud_decisions` tool description with
  filter parameters and read-only note.

## References

- GitHub issue #1032: authoritative requirement for
  this feature — durable, append-only, 180-day,
  redacted, run-ID-linked, CLI+MCP.

- Epic jflowers/gh-hud#1029 "Let a council settle
  routine supervisor decisions" — context; this spec
  is one slice (#1032) and does not cover the epic's
  other slices.

- Existing behavior: `pruneDecisions` (supervisor.go)
  and `superviseRuns` (supervisor_run.go) that today
  delete the only record; this spec makes their deletes
  log-preserving.

- Constitution Principles applied: I (Owner Decides —
  owner's verdict recorded), II (Never Lose Work —
  durable log), III (Fail Closed — outcome unknown
  until observed), V (Least Access — redaction, hub
  auth).

- Files touched per instructions: `internal/dispatch/`,
  `internal/api/`, `cmd/gh-hud/mcp.go`, `proto/`.

- Prior spec: `specs/001-supervisor-case-actions/`
  (case actions) — this log records actions where they
  were part of the applied decision.
