# Research: Supervisor Case Actions

**Branch**: `001-supervisor-case-actions`
| **Date**: 2026-12-12
| **Spec**: [spec.md](spec.md) | **Plan**: [plan.md](plan.md)

All NEEDS CLARIFICATION items for this feature were
resolved during `clarify`. This document records the
consolidated decisions made during Phase 0.

## Decision 1 — CaseAction wire shape

- **Decision**: Define `CaseAction` as a proto message
  with a closed `Kind` enum and per-kind param fields,
  embedded as `repeated CaseAction actions` on
  `Decision`. Keep `options: []string` on `Decision`
  alongside it. The Go domain type mirrors the proto
  shape (`Kind`, `Label`, `Repo`, `PrNumbers []int`,
  `RunID int64`, `JobName`, `Comment`, `Branch`) with
  `json:"...,omitempty"` so absent fields serialize as
  absent.
- **Rationale**: Proto3 `repeated` is backward-compat:
  older clients see an empty list; JSON omitempty
  preserves the existing `decisions.json` / `cases.json`
  shape for cases without actions. A message (not a
  free-form map) gives `buf breaking` and generated
  Go/Kotlin/Swift types for free, and avoids the
  bespoke parsing that an envelope would require.
- **Alternatives considered**:
  - Free-form `map<string, any>` on `Decision` —
    rejected: no generated types, no `buf breaking`
    guard, clients would re-implement validation.
  - Separate `CaseAction` top-level entity with its
    own file (`case_actions.json`) — rejected: actions
    are scoped to a decision; splitting them would
    require cross-file consistency and extra pruning.
  - Replacing `options` entirely — rejected:
    FR-004 mandates preservation for backward-compat
    rendering.

## Decision 2 — Action kind enumeration and tiers

- **Decision**: Enumerate exactly
  `rerun_workflow`, `rerun_check`, `reinspect`,
  `post_comment`, `noop_push`, `dispatch` as the
  allowed kinds (FR-001). Add an `ExecutionTier`
  derived property: `immediate` for
  `rerun_workflow`, `rerun_check`, `reinspect`,
  `post_comment`; `undoable` for `noop_push` and
  `dispatch`. The tier is not a separate proto
  field — it is a function of `Kind` — so the
  undo-window policy (FR-010) cannot diverge from
  the kind set.
- **Rationale**: Spec fixes the set and the undo
  policy. Deriving the tier from the enum keeps the
  policy in one place (`supervisor_action.go`) and
  prevents a supervisor emission from claiming
  `rerun_workflow` but carrying `tier: undoable`.
- **Alternatives considered**:
  - Explicit `tier` field on `CaseAction` — rejected:
    redundant, lets the supervisor lie about tier.
  - Collapsing `rerun_workflow` and `rerun_check`
    into one kind with a discriminator — rejected:
    they call different GitHub endpoints (workflow run
    re-run vs. check-suite re-run) and have different
    required params (`run_id` vs. `job_name`).

## Decision 3 — Structural-operation guard

- **Decision**: Enforce FR-008 with an allowlist in
  `supervisor_action.go`: only the six enumerated
  kinds MAY be emitted. A supervisor answer that
  carries an unknown `kind`, or a prompt injection
  attempting `merge` / `close` / `branchProtection`,
  is rejected as a validation failure and triggers
  the single retry (FR-005). There is no denylist to
  maintain; anything not in the allowlist is treated
  as prose.
- **Rationale**: An allowlist is fail-closed: new
  risky operations are not executable until they are
  deliberately added to the enum and wired in
  `supervisor_execute.go`. A denylist would be
  fail-open.
- **Alternatives considered**:
  - Denylist of `merge`, `close`, etc. — rejected:
    open to omission on future additions.
  - Model-side system-prompt-only guard — rejected:
    prompt text is not a security boundary.

## Decision 4 — Supervisor prompt extension

- **Decision**: Extend `hud-supervisor.md` with a
  third allowed answer shape where each option MAY
  carry `{"action": {"kind": ..., "label": ..., ...}}`
  alongside its option string. Keep the two existing
  answers (`link_fix`, `escalate` with prose-only
  `options`) unchanged. The Go side parses the last
  fenced ` ```json` block as today (`agentJSON`), but
  additionally tries to unmarshal a `CaseAction[]`
  alongside `Options`; when `kind` is absent the old
  prose-only path is used.
- **Rationale**: Backward-compatible: the agent MAY
  emit actions, not MUST (FR-005, US 3 scenario 3).
  One validation retry is already implemented in
  `askSupervisor` / `askAgent` (refusal prompt with
  validation error); the same path handles action
  validation failures without new retry machinery.
- **Alternatives considered**:
  - Separate agent/model for actions — rejected:
    extra latency, extra cost, and the case context
    is the same.
  - New fenced block type (e.g. ` ```actions-json`) —
    rejected: breaks the single `lastJSONBlock`
    contract and requires new parsing.

## Decision 5 — Execution endpoint and concurrency

- **Decision**: Expose
  `rpc ExecuteCaseAction(ExecuteCaseActionRequest)`
  on `HubService` with `case_id` + `action_index`;
  the Hub handler validates the index against the
  live `Decision` (FR-015), checks `decision.Facts`
  staleness via `CaseFacts.equal` semantics already
  used for escalation lapse, holds the per-case
  lock around validation and the in-flight
  transition. Immediate-tier backend calls run
  outside the lock behind the FR-019 flight guard,
  with a final liveness re-check (`CaseFacts.equal`)
  immediately before each immediate-tier side
  effect — a superseded decision found at the
  re-check suppresses the effect and returns the
  `superseded` status (FR-015); undo-tier expiry
  re-validation and side-effect commit run inside
  one critical section so a decision cannot be
  superseded between check and push (FR-010). The
  handler returns
  `result: string` (human-readable) and uses
  gRPC status codes `NOT_FOUND` / `OUT_OF_RANGE` /
  `FAILED_PRECONDITION` for the edge cases. A
  per-case `sync.Mutex` (or keyed lock map) guards
  concurrent execution of the same index so that two
  surfaces tapping the same action race safely:
  the first dispatch wins; the second request is
  rejected outright with `FAILED_PRECONDITION`
  ("already in flight") and never receives or
  shares the first's result — FR-019 strict
  first-tap-wins with no result-sharing path (the
  same rejection covers a decision superseded
  mid-flight).
- **Rationale**: Reuses the existing `checkDecision`
  / `Facts` / `Decided` machinery for staleness
  detection that issue #322 calls out. Per-case
  locking is narrow (only contended when two UIs tap
  the same chip/key at once) and avoids a global Hub
  write lock around GitHub I/O.
- **Alternatives considered**:
  - Optimistic dispatch without locking — rejected:
    would allow duplicate `noop_push` or double
    workflow re-run.
  - Moving the execution path into the `StateDir`
    file protocol (inbox file per action) — rejected:
    adds file I/O round-trips and does not compose
    with MCP / mobile clients.

## Decision 6 — GitHub API backends

- **Decision**: Route per FR-007 through the existing
  `gh` / GitHub REST client already used by
  `internal/dispatch/gh.go` and `fullsend_*`:
  `rerun_workflow` →
  `POST /repos/{owner}/{repo}/actions/runs/{run_id}/rerun`,
  `rerun_check` → check-suite re-run endpoint,
  `post_comment` → issues comments endpoint,
  `noop_push` → empty-commit push via the bot token's
  `git` helper, `dispatch` → existing `dispatch.go`
  agent dispatch, `reinspect` → `Reinspect(reinspect.go)`
  flow. Each call uses the existing GitHub client
  injected on `Dispatcher` so tests inject a fake.
- **Rationale**: No new auth plumbing: the same
  scoped bot token and `gh` config already power
  every dispatch operation. Error mapping is uniform
  (GH 404 → not-found, 403 → permission-denied,
  429 → rate-limited) per FR-017.
- **Alternatives considered**:
  - Direct `net/http` to GitHub — rejected:
    duplicates auth, retry, and rate-limit handling.
  - New service per kind — rejected: each action is a
    thin wrapper over one existing call.

## Decision 7 — Undo window UX

- **Decision**: Undo is a Hub-side deferred commit:
  `noop_push` and `dispatch` create a pending record
  keyed by `case_id:action_index` with a 5 s
  `time.AfterFunc`; the initial `ExecuteCaseAction`
  response returns `status: "pending_undo"` and the
  UI shows a cancel affordance (Android toast with
  undo button, TUI status line `undo [u]`). A
  follow-up `CancelPendingAction` call cancels
  the timer and returns `status: "cancelled"`. When
  the timer fires, the Hub performs the side effect
  and streams the final result via the existing
  `Subscribe` snapshot.
- **Rationale**: Server-side undo survives client
  disconnects and MCP races; the window duration
  matches FR-010's ~5 s without client clock skew.
  No new streaming RPC is needed — the existing
  snapshot stream carries the outcome.
- **Alternatives considered**:
  - Pure client-side countdown — rejected:
    disconnect before the window ends would leave the
    intent ambiguous.
  - Two-phase confirm dialog — rejected:
    adds friction for non-undo actions; undo toast
    is the lighter pattern the spec sketches.

## Decision 8 — MCP surface

- **Decision**: `hud_cases` (existing tool) returns
  the new `actions[]` inside each `Decision`
  payload without a new parameter; `hud_case_action`
  is a new tool with `case_id: string` and
  `action_index: integer` (0-based) returning
  `{result: string, status: string}`; and
  `hud_cancel_action` (same input shape) mirrors the
  Hub's `CancelPendingAction`. All are registered
  in `cmd/gh-hud/mcp.go` — the existing
  registration site, one source of truth with tasks
  T044-T046; handlers stay thin delegations — and
  the execute and cancel tools delegate to the same
  Hub RPC paths as the native clients.
- **Rationale**: FR-013 explicitly names these tool
  names and shapes. Keeping the dispatch in the Hub
  (not in the MCP process) means auth, concurrency,
  and staleness checks are not duplicated.
- **Alternatives considered**:
  - Single `hud_case_action` with `list` sub-command —
    rejected: forces an extra call; `hud_cases`
    already lists cases.

## Decision 9 — TUI and Android rendering

- **Decision**: TUI `caseLines` (or the case-detail
  view if one exists) renders each action as
  `[1] <label>  [2] <label>` adjacent to the case
  line; pressing `1`..`9` dispatches that index.
  Android `CaseRow` renders a `FlowRow` of
  `AssistChip` below the summary, identical in style
  to existing chips. Both surfaces call
  `ExecuteCaseAction` and surface the `result` string
  in the status line / snackbar. When `actions` is
  empty the views render exactly as before (FR-003).
- **Rationale**: Minimal new UI: reuses the TUI's
  existing keybind dispatch table and Android's
  existing Compose chip component. The 9-action cap
  follows the spec assumption (1-3 typical, 9 TUI
  max); excess actions are reachable via MCP or a
  follow-up enhancement.
- **Alternatives considered**:
  - Modal action picker — rejected: heavier than
    inline chips/keybinds for the 1-3 action case.
  - Swipe-to-execute — rejected: undiscoverable on
    TUI and unnecessary for MCP.

## Decision 10 — Test and quality gates

- **Decision**: Coverage strategy (required by
  Constitution IV): unit tests for `CaseAction`
  validation (all kinds, missing params, structural
  guard, out-of-bounds index, superseded decision,
  GitHub error mapping), fake GitHub client for
  execution dispatch tests, contract tests for
  proto JSON round-trip and Hub RPC status codes,
  integration tests for TUI `caseLines` golden
  snapshots and Android `:core:test` `CaseRow`
  Compose tests. CI gate is the existing
  `make ci` pipeline; no new gate is introduced.
- **Rationale**: Keeps verification close to the
  existing test layout (`supervisor_test.go`,
  `supervisor_run_test.go`, `hub_test.go`,
  `android/core/src/test`). Every decision in this
  document maps to at least one test scenario listed
  in `quickstart.md`.
- **Alternatives considered**:
  - New e2e harness hitting live GitHub — rejected:
    violates Testability (no network in unit tests)
    and would be flaky/rate-limited.
