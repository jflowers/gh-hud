# Feature Specification: Delegate Decisions by Kind

**Feature Branch**: `259-delegate-decisions-by-kind`

**Created**: 2026-12-29

**Status**: Draft

**Input**: User description: "Delegate decisions by kind
(issue #1035, part of epic jflowers/gh-hud#1029) — `mode =
\"act\"` is all or nothing and skips review; this change
lets the owner delegate specific kinds to the council."

**Origin**: GitHub issue #1035
(https://github.com/jflowers/gh-hud/issues/1035), part of
epic jflowers/gh-hud#1029 "Let a council settle routine
supervisor decisions" — traceable reference for all
requirements below. This spec covers only #1035; the epic's
other pieces are separate runs and its body is not edited
here.

**Change name**: delegate-decisions-by-kind

## User Scenarios & Testing *(mandatory)*

### User Story 1 — Choose Which Kinds Are Delegated
(Priority: P1)

As an owner, I want to list which decision kinds the
council may settle without me, so that I keep control
over what gh-hud does alone and what still waits for me.

This replaces the all-or-nothing `mode = "act"` that
either auto-applied every supervisor proposal or skipped
the council entirely.

**Why this priority**: This is the configuration gate for
the whole feature. Without it, delegation has no opt-in
and the owner cannot bound risk.

**Independent Test**: Can be fully tested by editing the
config `[supervisor] delegate` value, reloading, and
verifying which kinds the council is allowed to settle.

**Acceptance Scenarios**:

1. **Given** a config with no `delegate` entry, **When**
   the hub loads, **Then** the system MUST treat delegation
   as empty and MUST NOT auto-apply any council proposal.

2. **Given** a config with
   `delegate = ["link_fix", "wrap_up"]`, **When** the hub
   loads, **Then** the system MUST allow `link_fix` and
   `wrap_up` for council settlement and MUST NOT allow
   `epic_plan`.

3. **Given** a config with `delegate = ["epic_plan"]`,
   **When** the hub loads, **Then** the system MUST allow
   `epic_plan` and MUST NOT allow `link_fix`.

4. **Given** a config with an unknown kind in `delegate`,
   for example `delegate = ["release"]`, **When** the hub
   loads, **Then** the system MUST refuse the config with
   an error that names the never-delegable entry.

---

### User Story 2 — Delegated Link-Fix and Wrap-Up Apply
on Agreement (Priority: P1)

As an owner who delegated `link_fix` and `wrap_up`, I
want cases of those kinds to be settled automatically once
the council agrees, so that routine fixes do not wait for
me.

**Why this priority**: This delivers the value for the two
immediate-apply kinds. They are low-risk, bounded, and the
most frequent.

**Independent Test**: Can be fully tested by creating a
`shared_failure` case with a `link_fix` proposal, convening
a council that agrees, and verifying the decision applies
without owner input.

**Acceptance Scenarios**:

1. **Given** a `shared_failure` case with a `link_fix`
   proposal for `acme/app#42` and `delegate` includes
   `link_fix`, **When** the council verdict is `agreed`
   with that choice, **Then** the system MUST apply the
   decision and the case's PRs MUST show `fix in #42`.

2. **Given** a `release_due` case with a `wrap_up`
   proposal for PRs `[10, 11]` and tag `v0.9.0` and
   `delegate` includes `wrap_up`, **When** the council
   verdict is `agreed` with `wrap_up`, **Then** the system
   MUST apply it and open the wrap-up epic that leads to
   that tag.

3. **Given** a `wrap_up` action whose `pr_numbers` has 0
   or 6 entries, **When** `CaseAction.Validate` is called,
   **Then** it MUST return an error stating the 1-5 PR
   limit per issue #632 and the proposal MUST NOT apply.

4. **Given** a `link_fix` proposal for a delegated kind,
   **When** the council verdict is `escalate` or members
   disagree, **Then** the system MUST NOT apply the
   proposal and MUST leave the case waiting for the owner.

---

### User Story 3 — Epic Plan Objection Window
(Priority: P1)

As an owner who delegated `epic_plan`, I want a gateless
plan in a listed repo to sit in an objection window before
it is approved by the council, so that I can still approve
or object even when delegation is on.

**Why this priority**: Epic plans change the plan file and
can start many runs. Delegation for this kind needs the
extra safety of time and an explicit window.

**Independent Test**: Can be fully tested by proposing an
epic plan with no gates in a listed repo, convening a
council that agrees, and verifying the notification,
window counting, and approve/object paths.

**Acceptance Scenarios**:

1. **Given** `delegate` includes `epic_plan` and the owner
   configured the plan's repo in the allowlist, **When** an
   epic plan with no gates receives an `agreed` council
   verdict, **Then** the system MUST NOT apply immediately
   but MUST open an objection window and notify the owner
   that it opened.

2. **Given** an open objection window with the default
   duration of 4 hours, **When** the elapsed time is
   computed, **Then** it MUST count only hours between
   08:00 and 20:00 in the owner's local timezone; time
   outside that range MUST NOT advance the window.

3. **Given** an open objection window, **When** the owner
   approves, **Then** the system MUST apply the plan
   immediately, even though the window has not yet elapsed.

4. **Given** an open objection window, **When** the owner
   objects, **Then** the system MUST close the window
   without applying the plan and MUST record the objection.

5. **Given** a plan that has at least one gate, or whose
   repo is not in the allowlist, **When** the council
   agrees, **Then** the system MUST NOT open a window and
   MUST leave the plan for the owner.

6. **Given** an objection window that has elapsed (4 hours
   of counted time with no objection), **When** the system
   next evaluates it, **Then** the system MUST apply the
   plan.

---

### User Story 4 — Facts Re-Checked, Limits Enforced
(Priority: P2)

As an owner, I want delegated decisions to be bounded —
re-checked at apply time, limited per repo per day, and
limited to one per case until facts change — so that a
stale or runaway council cannot change state silently.

**Why this priority**: These are the safety caps the issue
requires. Without them, delegation could apply on stale
facts or repeatedly.

**Independent Test**: Can be fully tested by driving the
facts-change check, the per-repo daily cap, and the
per-case single-apply rule in isolation.

**Acceptance Scenarios**:

1. **Given** a delegated proposal whose council agreed,
   **When** the system is about to apply, it re-reads the
   live facts, and **Then** if any fact differs from the
   proposal's facts (PRs, base commit, stamp), the system
   MUST NOT apply and MUST leave the case for the owner.

2. **Given** a repo `acme/app` that already received 5
   council decisions today, **When** a sixth delegated
   proposal for that repo would otherwise apply, **Then**
   the system MUST NOT apply it and MUST keep the case for
   the owner.

3. **Given** a case `shared_failure|acme/app|ci` whose
   delegated decision was already applied once, **When**
   the same facts are still current and another matching
   proposal appears, **Then** the system MUST NOT apply a
   second time until the case's facts change.

4. **Given** that case's facts have changed (for example
   `prs` moved from `[10, 11]` to `[10, 11, 12]`),
   **When** a new council-agreed proposal arrives for the
   new facts, **Then** the system MAY apply again.

5. **Given** the per-repo daily count, **When** the local
   calendar day rolls over, **Then** the counter for that
   repo MUST reset to 0.

---

### User Story 5 — Pause Delegation and Refuse Forbidden Kinds
(Priority: P2)

As an owner, I want one command that stops all delegation
at once, and I want the hub to refuse a config that tries
to delegate a never-delegable kind, so that sensitive
operations never run without me.

**Why this priority**: The epic's never-delegable list is
an invariant: releases, public comments, gates, thresholds,
permissions, and credentials. `supervisor pause` is the
emergency brake.

**Independent Test**: Can be tested by setting a forbidden
kind in `delegate`, asserting load fails, and by issuing
`supervisor pause` and verifying delegation stops.

**Acceptance Scenarios**:

1. **Given** the hub is in delegated mode, **When** the
   owner runs `gh-hud supervisor pause`, **Then** the hub
   MUST stop all delegation at once and every case MUST
   thereafter wait for the owner until resumed.

2. **Given** the hub was paused, **When** the owner resumes
   delegation (for example via `gh-hud supervisor resume`
   or config reload without pause), **Then** the system
   MUST re-enable delegation only for the kinds listed in
   `delegate`.

3. **Given** a config with `delegate` containing any entry
   from the never-delegable list — cutting or approving a
   release, posting public comments or replies including
   `/ok-to-test`, clearing a gate, changing a quality
   threshold, changing permissions, or touching
   credentials — **When** the config loads, **Then** it
   MUST be refused with an error naming the forbidden entry.

4. **Given** the hub was paused, **When** a council-agreed
   proposal for a delegated kind would otherwise apply,
   **Then** the system MUST NOT apply it.

---

### Edge Cases

- What happens when `delegate` is set to `["link_fix",
  "wrap_up", "epic_plan"]` and a case of a new kind not
  in that set arrives — is it escalated regardless of its
  council verdict?
- How does the system handle a malformed `delegate` entry
  such as an empty string, duplicate entry, or wrong type
  (for example an integer) — is it refused or ignored?
- What happens when the owner's local timezone cannot be
  determined for the 08:00-20:00 window — does the count
  fall back to UTC or fail closed?
- What happens when the objection-window notification fails
  to deliver — does the window still open and count time?
- How does the fact re-check compare facts — strict
  equality of `prs`, `on_base`, `base_oid`, `stamp` — and
  what ordering rule applies to `prs`?
- What happens when two delegated cases in the same repo
  would apply at the same second and only one slot of the
  5-per-day limit remains?
- How does `supervisor pause` interact with an already
  open epic-plan objection window — is the window frozen
  or cancelled?
- What happens when the per-repo daily counter crosses a
  daylight-saving transition — does the 08:00-20:00 window
  shift with it?
- How does the per-case "once until facts change" rule
  treat stamp-only changes versus PR-set changes?
- What happens when a `wrap_up` action passes `Validate`
  but the tag is malformed or the release workflow is
  missing?

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: The system MUST expose a `[supervisor]`
  `delegate` config key that is an array of strings naming
  the kinds the council may settle without the owner.

- **FR-002**: `delegate` MUST default to empty; absent,
  null, or `[]` MUST mean no kind is delegated and no
  council proposal is auto-applied.

- **FR-003**: The allowed values for `delegate` MUST be
  `link_fix`, `wrap_up`, and `epic_plan`; any other value
  MUST cause the config load to fail with an error naming
  the value and its position. This allowlist check MUST run
  after the FR-004 never-delegable check, which fails first
  for values that are both unknown and forbidden.

- **FR-004**: The never-delegable kinds — cutting or
  approving a release, posting public comments or replies
  including `/ok-to-test`, clearing a gate, changing a
  quality threshold, changing permissions, and touching
  credentials — MUST be refused when they appear in
  `delegate`, even if spelled identically to a delegable
  kind's substring. This check MUST run before the FR-003
  allowlist check, so a value that is both unknown and
  forbidden (for example `release`) fails with the
  never-delegable error.

- **FR-005**: For an entry of `delegate` that is empty,
  duplicated, or not a string, the config load MUST fail
  with an error naming the entry.

- **FR-006**: `link_fix` and `wrap_up` MUST be applicable
  kinds: when `delegate` lists the kind and the council
  verdict is `agreed` for the proposal's choice, the hub
  MUST apply the decision without waiting for the owner.

- **FR-007**: `CaseAction.Validate` MUST enforce that a
  `wrap_up` action carries 1 to 5 PR numbers inclusive
  per issue #632; outside that range it MUST return an
  error stating the bound.

- **FR-008**: `epic_plan` MUST apply only for an epic plan
  that has no gates.

- **FR-009**: `epic_plan` MUST apply only in a repo that
  the owner has listed for epic-plan delegation (the
  allowlist for this kind).

- **FR-010**: For `epic_plan`, after an `agreed` verdict
  the system MUST NOT apply immediately; it MUST open an
  objection window, default 4 hours, counting only hours
  between 08:00 and 20:00 in the owner's local timezone.

- **FR-011**: When the objection window opens, the system
  MUST notify the owner that it opened, naming the epic,
  the plan, and how to approve or object.

- **FR-012**: At any time while the window is open, the
  owner MUST be able to approve (which MUST apply the plan
  immediately) or object (which MUST close the window
  without applying).

- **FR-013**: When the window elapses with no objection,
  the system MUST apply the plan; if the owner objected,
  it MUST NOT apply.

- **FR-014**: Facts MUST be re-checked immediately before
  any delegated apply; if the live facts differ from the
  proposal's facts, the system MUST NOT apply and MUST
  leave the case for the owner (fail closed).

- **FR-015**: The system MUST enforce at most 5 council
  decisions per repo per calendar day; a sixth MUST NOT be
  auto-applied for that repo on that day.

- **FR-016**: The system MUST enforce at most one
  auto-apply per case until that case's facts change; a
  second apply for the same facts MUST be refused.

- **FR-017**: The daily counter for FR-015 MUST reset at
  the local calendar-day boundary and be keyed by repo.

- **FR-018**: The per-case record for FR-016 MUST be keyed
  by case ID and the last applied facts, so that a facts
  change re-enables one apply.

- **FR-019**: The command `gh-hud supervisor pause` MUST
  stop all delegation at once; while paused, every
  delegated kind MUST behave as non-delegated.

- **FR-020**: While paused, council agreement MUST NOT
  cause any apply, and open objection windows MUST NOT
  advance toward apply.

- **FR-021**: Resuming from pause (via `gh-hud supervisor
  resume` or equivalent config reload that clears pause)
  MUST re-enable delegation only for the kinds currently
  listed in `delegate`.

- **FR-022**: The never-delegable list MUST be refused at
  config load time, not at convene or apply time, so a
  misconfiguration is visible before any council runs.

- **FR-023**: All file writes for delegation state (daily
  counters, per-case applied record, pause state,
  objection windows) MUST be durable across restarts, use
  the hub's state directory, and for rewrites use the
  atomic discipline (temp file then rename, mode 0600).

- **FR-024**: The Hub API MUST remain additive; existing
  proto fields MUST keep their meaning and clients of a
  different version MUST remain compatible.

- **FR-025**: When `delegate` is non-empty and
  `mode = "act"` is also set, config load MUST emit a
  warning that `delegate` governs and `mode` is ignored;
  `delegate` MUST take precedence over `mode` for
  delegated kinds.

- **FR-026**: Every delegated apply — immediate
  `link_fix`/`wrap_up` applies and `epic_plan` window
  elapse/approve — MUST record a 258 durable decision-log
  entry with `SettledBy=council` and `Settlement=applied`
  through the existing `RecordDecision` capture, so
  delegated settlements are visible in `gh-hud decisions`.

### Key Entities *(include if feature involves data)*

- **Delegation Config**: The owner's allowlist for council
  settlement. Attributes: `delegate` (set of allowed kinds
  from `link_fix`, `wrap_up`, `epic_plan`); effective
  default empty.

- **Council Decision**: A verdict the council convened
  over a supervisor proposal. Attributes: case facts as
  seen at proposal time, model opinions, verdict kind
  (`agreed`/`escalate`), chosen option, and summary.

- **Wrap-Up Action**: An executable step for `wrap_up`;
  carries the PRs to finish and the release tag they lead
  to. Attributes: `repo`, `pr_numbers` (1-5 inclusive,
  per #632), `tag` (`vX.Y.Z`).

- **Objection Window**: Time-bounded hold for `epic_plan`.
  Attributes: epic/plan identity, repo, open time, counted
  duration (default 4h in 08:00-20:00 local), state
  (`open`/`elapsed`/`approved`/`objected`).

- **Apply Guard**: The pre-apply facts check plus the
  caps. Attributes: proposal facts vs live facts, per-repo
  daily count (5/day), per-case applied stamp, global
  pause flag.

- **Never-Delegable Kind**: A kind the system MUST never
  auto-apply: release cut/approval, public comments or
  replies including `/ok-to-test`, gate clear, threshold
  change, permission change, credential use.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: An owner can set exactly which kinds are
  delegated: a config with `delegate = ["link_fix",
  "wrap_up"]` leaves `epic_plan` owner-only and a config
  with no `delegate` leaves every case owner-only.

- **SC-002**: Delegated `link_fix` and `wrap_up` no longer
  wait for the owner: 100% of council-agreed proposals for
  those kinds apply without manual approval.

- **SC-003**: `wrap_up` PR bounds are enforced before
  apply: every action with 0 or 6+ PRs is rejected by
  `Validate` with the 1-5 bound per #632 and is not
  applied.

- **SC-004**: `epic_plan` never applies on a gated plan
  or in an unlisted repo: 0% of granted `epic_plan`
  proposals with a gate or outside the allowlist open a
  window.

- **SC-005**: `epic_plan` always passes through the
  objection window: 100% of agreed `epic_plan` proposals
  in a listed, gateless plan open a window, notify the
  owner, and only apply after elapsed counted time or
  explicit approval, with objection always preventing
  apply.

- **SC-006**: The 08:00-20:00 local counting is observable:
  a window opened at 19:00 local reaches counted 4 hours
  only after spanning multiple calendar hours that include
  off-hours that did not count.

- **SC-007**: Stale facts never apply: 100% of delegated
  proposals whose live facts changed before the apply check
  are not applied.

- **SC-008**: Per-repo daily cap holds: the sixth council
  decision for the same repo on the same calendar day is
  never auto-applied.

- **SC-009**: Per-case single-apply holds: the same case
  with unchanged facts is never auto-applied twice, and
  once its facts change it may be applied once more.

- **SC-010**: `supervisor pause` stops everything at once:
  while paused, 0% of delegated kinds auto-apply, and
  resumption restores only the listed kinds.

- **SC-011**: Forbidden kinds are refused at load: a config
  listing any never-delegable kind fails to load with an
  error naming the entry, before any council convenes.

- **SC-012**: All delegation state survives restart: daily
  counters, per-case stamps, pause, and windows are
  unchanged after a hub restart within their validity.

## Assumptions

- `mode = "act"` remains for backward compatibility but
  is superseded by per-kind `delegate` when present; the
  load-time precedence warning is normative in FR-025.

- The never-delegable list is derived from epic #1029's
  rules: cutting/approving a release, public comments and
  replies (including `/ok-to-test`), clearing a gate,
  changing a quality threshold, changing permissions, and
  touching credentials.

- "Listed repo" for `epic_plan` means a repo the owner
  configured as eligible for that kind (for example a
  `[supervisor] epic_plan_repos` allowlist); empty means
  no repo is eligible.

- The objection window default is 4 hours; it is
  configurable and counts only 08:00-20:00 in the owner's
  local timezone as retrieved from the OS.

- Notification that the window opened uses the hub's
  existing owner-notification channel (hub snapshot alert
  and/or configured notify path).

- "Facts" for the re-check are the case's live facts:
  for `shared_failure` its `prs`, `on_base`, `base_oid`;
  for `release_due`/`wrap_up` and `epic_plan` where
  applicable its stamp-equivalent; compared by strict
  equality.

- The 5-per-repo-per-day cap and the once-per-case
  until-facts-change cap are the only delegation caps;
  other epic or dispatch caps remain as configured
  elsewhere.

- `supervisor pause` is durable until an explicit resume;
  a restart does not clear pause.

- Council verdict `agreed` is unanimous; any dissent,
  timeout, or invalid reply is `escalate` and is never
  delegated per existing council FR-006/FR-007.

## Dependencies

- Supervisor and case infrastructure (`cases.json`,
  `decisions.json`, council `proposals.json` and verdicts)
  as introduced by earlier epic slices.

- Council convening (`internal/dispatch/supervisor_council.go`)
  with its lenses, vendor-diversity check, and fail-closed
  `too few reviewers` escalation.

- `internal/config` TOML load, warnings, and
  `validateValue` helpers; `internal/hub` snapshot and
  API; `cmd/gh-hud` CLI for `supervisor pause`.

- Existing durable decision log (#1032) for the record of
  who settled what; FR-026 requires every delegated apply
  to record its settlement there with settled_by=council.

- `internal/epic` plan loader and gate detection for
  "plan with no gates".

## Out of Scope

- Changing how the council decides; this feature only
  gates which kinds may be auto-applied on `agreed`.

- Editing epic jflowers/gh-hud#1029's body to mark
  progress — explicitly forbidden per instructions.

- Adding new never-delegable categories beyond those the
  epic names; governance decides that list.

- Automatic wakeup of an external chat agent on window
  open; notification is the hub-native channel only.

- Learning from past council decisions to auto-tune
  delegation; the 5-per-day and per-case caps are fixed
  and manually configured.

## Documentation Impact

- **README**: New `[supervisor] delegate` section; table
  of allowed and never-delegable kinds; the five supervisor
  CLI commands (`pause`, `resume`, `approve <window-id>`,
  `object <window-id>`, `windows`); the three config keys
  (`delegate`, `epic_plan_repos`, `objection_window`);
  objection-window behavior and the 08:00-20:00 counting
  rule.

- **CHANGELOG**: Entry under `[Unreleased]` describing
  per-kind delegation, `wrap_up` 1-5 bound via
  `CaseAction.Validate`, epic-plan window, caps, pause,
  and config-load refusal.

- **docs/config.md (if present)**: Config reference for
  `delegate`, `epic_plan_repos`, objection-window
  duration. No `docs/` directory exists in the repo
  today, so this target stays dormant until one is
  created; no task covers it and that drop is
  deliberate.

- **Blog opportunity (acknowledgment, not a task)**:
  per-kind delegation replacing all-or-nothing
  `mode = "act"`, the new supervisor CLI surface, and
  the time-windowed epic-plan gate meet the blog
  thresholds; flagged for post-implementation comms.

- **Tutorial opportunity (acknowledgment, not a
  task)**: the configure-`delegate` → objection-window
  → approve/object → pause workflow has timed counting
  and pause-freeze semantics that benefit from a guided
  walkthrough once the MVP ships; flagged for
  post-implementation docs.

## References

- GitHub issue #1035: authoritative requirement for this
  feature — per-kind delegate, wrap-up 1-5, epic-plan
  window 08:00-20:00, re-check, 5/day, once-per-case,
  pause, never-delegable refused at load.

- Epic jflowers/gh-hud#1029 "Let a council settle routine
  supervisor decisions" — context; this spec is one slice
  (#1035) and does not cover the epic's other slices.

- Prior spec: `specs/001-supervisor-case-actions/` (case
  actions and `Validate`) — this spec extends it to
  delegated apply and adds the `wrap_up` 1-5 bound.

- Issue #632: source of the `wrap_up` 1-5 PR limit that
  `CaseAction.Validate` now enforces.

- Constitution Principles applied: I (Owner Decides — owner
  chooses delegated kinds and can pause or object),
  III (Fail Closed — re-check, never-delegable refuse,
  pause), V (Least Access — no new token scope, hub auth
  on listeners).

- Files touched per instructions: `internal/dispatch/`,
  `internal/config/`, `internal/hub/`, `cmd/gh-hud/`.

