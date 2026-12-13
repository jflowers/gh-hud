# Feature Specification: Supervisor Case Actions

**Feature Branch**: `001-supervisor-case-actions`

**Created**: 2026-12-12

**Status**: Reviewed (all spec artifacts complete and council-reviewed; implementation pending)

**Input**: User description: "Supervisor cases: structured
actions the owner can execute from the UI. Escalated supervisor
cases today show only a summary and free-text options: the case
card doesn't surface which PRs are involved, the supervisor's
concrete suggestions (re-run this workflow, post `/ok-to-test`,
push a no-op commit) render as prose with nothing to tap, and
the `Decision.options` field is never rendered by the Android
`CaseRow`, the TUI `caseLines`, or the MCP tool description.
This change adds structured, executable actions (CaseAction) to
supervisor decisions."

**Origin**: GitHub issue #322
(https://github.com/jflowers/gh-hud/issues/322) — traceable
reference for all requirements below.

**Change name**: supervisor-case-actions

## User Scenarios & Testing *(mandatory)*

### User Story 1 — Execute Low-Risk Action On Tap
(Priority: P1)

As an owner viewing an escalated supervisor case, I want to
tap a concrete action button (for example re-run a failed
workflow or post an approval comment) so that I can resolve
the case without manually navigating to GitHub or typing
commands.

**Why this priority**: This is the core value — turning
prose suggestions into one-tap executions. Without it, cases
remain read-only and the owner must translate prose into
manual GitHub operations.

**Independent Test**: Can be fully tested by opening an
escalated case that carries a `rerun_workflow` or
`post_comment` action, tapping the action chip/button, and
verifying the remote GitHub state changes (workflow re-run
triggered, comment posted).

**Acceptance Scenarios**:

1. **Given** an escalated case whose decision carries a
   `rerun_workflow` action with a valid run ID, **When** the
   owner taps the action, **Then** the system MUST trigger a
   re-run of that workflow run and return a success result.

2. **Given** an escalated case whose decision carries a
   `post_comment` action with text `/ok-to-test`, **When**
   the owner taps the action, **Then** the system MUST post
   that comment to the target repository and return a
   success result.

3. **Given** an escalated case with two executable actions,
   **When** the owner views the case card, **Then** both
   actions MUST be visible as distinct tappable elements
   alongside the human-readable summary.

4. **Given** an escalated case with no actions (backward
   compatible), **When** the owner views it, **Then** the
   case MUST render its summary and free-text options
   without error and without empty action UI.

### User Story 2 — Undo Window For Potentially
Disruptive Actions (Priority: P1)

As an owner, I want a brief cancel window after tapping a
potentially disruptive action (empty commit push, agent
dispatch) so that I can abort an accidental tap before side
effects become permanent.

**Why this priority**: Undo-tier actions modify repo history
or consume agent budget. Without a safety window, accidental
taps cause irreversible noise.

**Independent Test**: Can be tested by tapping a `noop_push`
or `dispatch` action and verifying a cancel affordance
appears for approximately five seconds before execution
commits.

**Acceptance Scenarios**:

1. **Given** a case with a `noop_push` action, **When** the
   owner taps it, **Then** the system MUST show a cancel
   affordance with an undo window of approximately five
   seconds before pushing the empty commit.

2. **Given** a `noop_push` action in its undo window,
   **When** the owner taps cancel, **Then** the system MUST
   NOT push any commit and MUST report the cancellation.

3. **Given** a `noop_push` action whose undo window has
   elapsed without cancellation, **When** the window
   closes, **Then** the system MUST execute the push and
   report the result.

### User Story 3 — Supervisor Emits Structured Actions
(Priority: P2)

As a system operator, I want the supervisor to emit
structured actions alongside its human-readable options so
that the UI can offer tappable executions without losing the
readable explanation.

**Why this priority**: Actions only exist if the supervisor
produces them. This story validates the prompt extension,
validation retry, and backward-compatible emission.

**Independent Test**: Can be tested by triggering supervisor
evaluation on a failing check suite and inspecting the
resulting decision for well-formed actions paired with
human-readable options.

**Acceptance Scenarios**:

1. **Given** a failing workflow that the supervisor can
   resolve by re-running, **When** the supervisor produces
   an `escalate` decision, **Then** the decision MUST
   contain both a human-readable option string and a typed
   action with the concrete run ID and repository.

2. **Given** the supervisor emits an action that fails
   structural validation (for example missing required run
   ID), **When** validation rejects it, **Then** the system
   MUST retry the supervisor once with a validation error
   prompt before accepting the decision.

3. **Given** the supervisor cannot determine a concrete
   action, **When** it escalates, **Then** the decision MUST
   remain valid with only free-text options and an empty
   actions list.

### User Story 4 — View Actions Across All Surfaces
(Priority: P2)

As an owner, I want to see and execute case actions
consistently across Android, Mac TUI, and MCP so that I
can resolve cases from any interface I use.

**Why this priority**: The feature spans three UI surfaces.
Each MUST surface actions independently; the swarm's
composability depends on each surface working alone.

**Independent Test**: Can be tested by creating a case with
actions and verifying each surface independently renders and
executes them.

**Acceptance Scenarios**:

1. **Given** a case with actions viewed on Android,
   **When** the owner opens the case row, **Then** each
   action MUST render as a tappable chip below the summary
   and tapping MUST call the execution endpoint.

2. **Given** a case with actions viewed in the Mac TUI,
   **When** the owner views the case list, **Then** each
   action MUST show a numbered keybind (1, 2, 3) next to the
   case line and pressing the number MUST execute that
   action.

3. **Given** a case with actions queried via the MCP
   `hud_cases` tool, **When** the tool returns, **Then** the
   response MUST include the actions array with kind, label,
   and parameters for each action.

4. **Given** the MCP `hud_case_action` tool is called with
   a valid case ID and action index, **When** the tool
   executes, **Then** it MUST execute the referenced action
   and return the result string.

### User Story 5 — Structural Suggestions Remain
Read-Only (Priority: P3)

As an owner viewing a case that requires a structural
change (merge, branch protection update, gate rule change),
I want a clear readable instruction rather than a button so
that I am not misled into thinking a destructive operation
is one tap away.

**Why this priority**: Prevents the system from offering
high-risk one-tap executions that should require deliberate
manual judgment.

**Independent Test**: Can be tested by producing a case
where the supervisor suggests a structural change and
verifying it appears as free-text with no executable action.

**Acceptance Scenarios**:

1. **Given** the supervisor determines a branch protection
   change is needed, **When** it escalates, **Then** the
   decision MUST contain the suggestion as a free-text
   option string and MUST NOT contain an executable action
   for that suggestion.

2. **Given** a case with only structural suggestions,
   **When** the owner views it, **Then** the case MUST show
   the suggestions as readable text with no action buttons.

### Edge Cases

- What happens when the action's target run ID no longer
  exists at execution time (deleted, expired)?
- How does the system handle concurrent execution of the
  same action index by two surfaces at once?
- What happens when the GitHub API returns a permission
  error for the requested action (insufficient token
  scope)?
- How does the system handle an action index that is out
  of bounds for the live decision at execution time?
- What happens when the supervisor emits more actions than
  the UI can display (for example more than nine for TUI
  numbered keybinds)?
- How does the system handle a `noop_push` when the target
  branch has moved since the decision was made?
- What happens when the MCP caller supplies an unknown
  `case_id` or non-numeric `action_index`?
- How does the system handle a case whose decision was
  superseded between view and tap (stale action)?
- What happens when the dispatch target for a `dispatch`
  action is unavailable or rate-limited?

## Requirements *(mandatory)*

### Functional Requirements

The normative bounds, wire shapes, and mappings in
`data-model.md` and `contracts/*.md` are part of
this specification's acceptance criteria by
reference: they elaborate the requirements below
and never contradict them — modifying them is a
spec change requiring the same review. The FRs are
the authoritative intent.

- **FR-001**: The system MUST define a scoped enumeration
  of action kinds covering `rerun_workflow`,
  `rerun_check`, `reinspect`, `post_comment` (execute on
  tap), `noop_push`, `dispatch` (execute with undo
  window), and MUST treat the set as open for future
  extension without breaking existing clients.

- **FR-002**: The system MUST represent each executable
  action with at minimum a kind, a human-readable label
  for the button, and the parameters required to execute
  it (repository, PR numbers, run IDs, job name, comment
  text) where applicable. All action parameters MUST be
  validated against the normative bounds in
  `data-model.md` (repository pattern and length, numeric
  ranges and cardinality, field length ceilings, no
  control characters) before any backend dispatch;   values
  that fail validation MUST fail structural validation
  and take the single supervisor retry path (FR-005).
  Parameters are untrusted data: the Hub MUST pass
  them to backends via typed API calls or
  argument-vector execution — never through shell
  interpolation. Each action's `repo` MUST name a
  repository involved in the case's live facts;
  actions targeting any other repository MUST fail
  validation and take the single supervisor retry
  path (FR-005). For actions carrying `comment`, a
  first-line slash-command MUST name a command in
  the configured per-repo safe-command allowlist
  (default set: `/ok-to-test`, `/retest`,
  `/fs-review`, `/fs-fix`); any other leading
  command MUST fail validation and take the single
  supervisor retry path (FR-005), so prompt-injected
  prose can never reach a privileged bot command.
  Non-command prose comments remain subject to the
  `data-model.md` `comment` bounds.

- **FR-003**: The system MUST attach actions to supervisor
  `escalate` decisions as an optional collection;
  decisions without actions MUST remain valid and MUST be
  rendered without error (backward compatibility).

- **FR-004**: The system MUST preserve the existing
  human-readable `options` field on decisions alongside
  actions; every action SHOULD have a corresponding
  human-readable option string for backward-compatible
  rendering.

- **FR-005**: The system MUST extend the supervisor prompt
  to accept a third answer format where each option MAY
  carry a structured action, and MUST perform exactly one
  validation retry when an emitted action fails to parse
  or fails structural validation.

- **FR-006**: The system MUST expose an execution endpoint
  that accepts a case identifier and an action index,
  validates the index against the live decision, and
  dispatches the action to the appropriate backend. The
  case identifier MUST be validated against input bounds
  — non-empty, at most 512 characters, and free of control
  characters and newlines — before any existence check or
  audit write; payloads failing these bounds MUST be
  rejected with `INVALID_ARGUMENT`, and any audit entry
  for such a rejection MUST echo a sanitized, truncated
  form of the payload, never the raw bytes.

- **FR-007**: The execution endpoint MUST route
  `rerun_workflow` actions to the GitHub Actions API
  re-run endpoint, `rerun_check` actions to the
  check-suite re-run endpoint, `post_comment` actions
  to the repository comment API, `noop_push` actions
  to an empty commit push via the bot token,
  `dispatch` actions to the existing agent dispatch
  mechanism, and `reinspect`
  actions to the existing reinspection flow. For
  `noop_push`, the target branch MUST be a PR head
  branch tracked in the case's live facts — the
  branch is REQUIRED whenever the action involves
  more than one PR (a missing `branch` fails
  validation into the FR-005 retry) and is
  inferred from the sole PR's head branch only
  when exactly one PR is involved; the system
  MUST NOT push to arbitrary refs.

- **FR-008**: The system MUST enforce that structural
  operations (merge, close/reopen, branch protection
  changes, gate rule changes) are never offered as
  executable actions; they MUST be surfaced only as
  free-text suggestions in the options field.

- **FR-009**: The system MUST require an explicit owner
  tap or tool call for every action execution; the system
  MUST NOT auto-execute any action.

- **FR-010**: The system MUST provide an undo window of
  approximately five seconds for `noop_push` and
  `dispatch` actions, during which the owner MAY cancel
  and the system MUST NOT commit side effects. At
  window expiry the system MUST re-validate that the
  decision is still live (via `CaseFacts.equal`) and,
  for `noop_push`, that the target branch is still the
  live PR head, before committing the side effect;
  failed re-validation MUST suppress the side effect
  and record the outcome as `superseded`.

- **FR-011**: The Android surface MUST render each action
  as a tappable chip below the case summary and MUST
  invoke the execution endpoint on tap; undo-tier actions
  MUST show a cancel affordance (for example a toast with
  an undo button) during the undo window.

- **FR-012**: The Mac TUI surface MUST render each action
  with a numbered keybind (1, 2, 3) adjacent to the case
  line and MUST execute the corresponding action when the
  owner presses that number.

- **FR-013**: The MCP `hud_cases` tool MUST return actions
  as part of the decision payload without requiring a
  separate call, and the system MUST expose new
  `hud_case_action` (execute) and `hud_cancel_action`
  (cancel an undo-window action via `CancelPendingAction`)
  tools that accept `case_id` and `action_index` and
  return the execution or cancellation result.

- **FR-014**: The Hub API MUST expose the new
  `ExecuteCaseAction` RPC with request fields `case_id`
  and `action_index` and response fields `result`
  (human-readable outcome) and `status` (one of `ok`,
  `pending_undo`, `superseded`, `error`), and MUST
  extend the `Decision` message with a repeated
  `CaseAction` field. `cancelled` outcomes are
  returned only by the `CancelPendingAction` RPC
  (FR-010, FR-013).

- **FR-015**: The execution endpoint MUST validate that the
  action index is within bounds of the live decision at
  execution time and MUST return a clear error when the
  index is invalid, the case is unknown, or the decision
  has been superseded. The endpoint MUST reject `case_id`
  payloads failing the FR-006 input bounds (empty,
  over-length, or control-character payloads) with a
  clear error before any existence check or audit write.
  Immediate-tier actions MUST also
  re-validate decision liveness (`CaseFacts.equal`)
  immediately before committing their side effect; a
  superseded decision found at the re-check suppresses
  the side effect and returns the `superseded` status.

- **FR-016**: The system MUST surface the involved pull
  request identifiers on the case card when actions
  reference PRs, so the owner can see scope before
  tapping.

- **FR-017**: The system MUST handle GitHub API errors
  (not found, permission denied, rate limited) for action
  execution: each mapped error MUST return a distinct,
  human-readable error result with `status: "error"`
  (mapping per `contracts/hub-api.md`), error results
  MUST be sanitized so credentials, bot-token details,
  and raw GitHub response bodies never appear in
  result text — result text is constructed only from
  an allowlist of fields (status, action kind,
  target repo/PR/run identifiers, and the mapped
  GitHub error code and message) — and the system
  MUST NOT crash or corrupt case state on error.
  Failures beyond the mapped set — 5xx responses,
  network timeouts, malformed response bodies —
  MUST be handled as `status: "error"` with a
  sanitized human-readable result and a generic
  retry hint (the failed action's kind plus a
  re-tap suggestion, never raw error bodies); a
  pending undo-window timer MUST NOT hang on such
  a failure and completes with the error result.

- **FR-018**: The system MUST restrict the
  `ExecuteCaseAction` and `CancelPendingAction` RPCs and
  the `hud_case_action` and `hud_cancel_action` MCP
  tools to authenticated owner callers verified through
  the Hub's existing single-owner trust boundary
  (tailnet identity or equivalent); all other callers
  MUST be denied with a permission error, and every
  accepted execution and cancellation MUST be attributed
  (caller, case, action kind, target) in the execution
  audit log.

- **FR-019**: The Hub MUST enforce first-tap-wins
  idempotency for the execution endpoint: while an
  execution or undo window is in flight for one case
  and action index, a subsequent request for the same
  pair MUST be rejected with a clear "already in
  flight" result and MUST NOT double-execute the side
  effect. Every execution attempt — accepted or
  rejected — MUST be recorded in the execution audit
  log with caller, case, action kind, target, and
  outcome.

### Key Entities

- **Case**: An escalated supervisor finding requiring owner
  attention. Attributes include identifier, summary,
  involved repositories and pull requests, current
  decision, and creation timestamp.

- **Decision**: The supervisor's judgment on a case. Kind
  is `escalate` for this feature; attributes include
  summary, human-readable options, and an optional list of
  structured actions.

- **CaseAction**: One concrete, owner-executable step.
  Attributes include kind (scoped enum), label (button
  text), repository, pull request numbers, run identifiers,
  job name, and comment text. Only the fields relevant to
  the kind are populated.

- **Execution Result**: The outcome of an action
  execution. Attributes include success or error status and
  a human-readable result message describing what happened
  or why it failed.

- **Undo Window**: A transient state for undo-tier actions.
  Attributes include the pending action, remaining cancel
  time, and cancellation status.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Owners can execute a low-risk case action
  (re-run workflow, reinspect, post comment) in under
  five seconds from viewing the case.

- **SC-002**: One hundred percent of escalated cases that
  carry actions render both the human-readable option and
  the tappable action without visual regression on Android
  and TUI.

- **SC-003**: Ninety-five percent of `post_comment` and
  `rerun_workflow` action executions triggered from the UI
  succeed on first tap when GitHub permissions are
  correctly configured.

- **SC-004**: Cases without actions (backward-compatible
  path) render identically to before the feature, with no
  empty action UI or error state.

- **SC-005**: Structural suggestions (merge, branch
  protection, gate changes) never appear as executable
  buttons; they appear only as readable instructions in
  one hundred percent of cases.

- **SC-006**: Undo-tier actions (`noop_push`, `dispatch`)
  show a cancel affordance for approximately five seconds
  and respect cancellation in one hundred percent of
  trials.

- **SC-007**: The MCP `hud_cases` response includes actions
  when present, and the `hud_case_action` tool executes a
  valid action and returns a result within the same
  latency budget as other MCP tools.

### Post-Rollout Observation (telemetry, not a pre-merge gate)

- **SC-008**: Within the first two weeks after rollout,
  the execution audit log (FR-018) records at least one
  case-action execution per review day on which the
  supervisor raised an escalated case — an adoption
  proxy measured from the audit log and verified as
  post-rollout telemetry rather than a pre-merge
  regression gate.

## Assumptions

- The existing supervisor, Hub, Android, TUI, and MCP
  surfaces are operational and can be extended without
  replacing their current architecture.

- GitHub API credentials available to the Hub have
  sufficient scope to re-run workflows, post comments, and
  push empty commits where the bot is authorized;
  permission failures are handled as user-visible errors.

- The supervisor's language model can be prompted to emit
  structured JSON alongside prose and can self-correct on
  one validation retry; persistent malformation is treated
  as a no-action escalation.

- Owners understand that tapping an action is an explicit
  consent to execute; no additional confirmation dialog is
  required beyond the undo window for undo-tier actions.

- The maximum number of actions per decision is small
  (typically one to three); UI truncation or pagination for
  unusually large action lists is an implementation detail
  that preserves at least the first nine actions for TUI
  keybinds.

- The existing `Reinspect()` and agent dispatch mechanisms
  are reusable for `reinspect` and `dispatch` action kinds
  without modification to their core semantics.

- Case identifiers are stable between view and execution
  for at least the duration of the undo window; superseded
  decisions are detectable and result in a clear error
  rather than silent wrong-target execution.

- Android, TUI, and MCP clients are independently
  deployable; each surface degrades gracefully when the
  Hub's execution RPC is temporarily unavailable.

## Dependencies

- GitHub Actions API and Issues/Comments API availability
  and rate limits.

- Bot token with push permission for `noop_push` in
  repositories where that action is offered.

- Supervisor prompt versioning and validation infrastructure
  for the retry-on-parse-failure flow.

- Proto definition and Hub API deployment for
  `ExecuteCaseAction` and `CaseAction` message changes.

## Out of Scope

- Merging, closing or reopening pull requests, changing
  branch protection, or changing gate rules — these remain
  as free-text suggestions only and MUST NOT be implemented
  as executable actions in this feature.

- Modifying the supervisor's existing `link_fix`,
  `escalate`, or `answer` decision kinds beyond augmenting
  `escalate` with optional actions.

- Automatically executing any action without explicit owner
  interaction (tap, key press, or tool call).

- Notification, scheduling, or batch execution of actions
  across multiple cases at once.

## Documentation Impact

- **README** (`README.md`): document the Android action
  chips, Mac TUI numbered keybinds, the undo-window
  affordance, and the `hud_case_action` /
  `hud_cancel_action` MCP tools in the existing
  Hub/MCP and TUI tables (task T062).
- **CHANGELOG** (`CHANGELOG.md`, created if absent):
  entry covering structured case actions, the undo
  window, and backward compatibility (task T063).
- **Website pipeline**: supervisor prose suggestions
  turning into one-tap actions with a
  cancel-before-commit window meets the blog
  significance threshold, and the tap → cancel →
  result workflow deserves a tutorial; separate
  `unbound-force/website` tracking issues — one
  blog, one tutorial — open at rollout (task T061).
- **Website reference docs**: update the Hub API
  reference (`ExecuteCaseAction`,
  `CancelPendingAction`) and the MCP tools
  reference (`hud_cases` actions payload,
  `hud_case_action`, `hud_cancel_action`) so the
  docs site matches the wire surface (tracked with
  the website issues, task T061).

## References

- GitHub issue #322: authoritative design for this feature.
- Existing supervisor flow: `Decision.options` rendering
  gap on Android `CaseRow`, TUI `caseLines`, and MCP
  `hud_cases` tool description.
- Constitution principles applied: Autonomous Collaboration
  (artifact-based supervisor output), Composability First
  (each UI surface works alone), Observable Quality
  (execution results are machine-parseable), Testability
  (isolated validation of action dispatch), Security by
  Default (least-privilege GitHub token use, input
  validation on `case_id` and `action_index`,
  owner-only caller authorization on the execution
  endpoint).

