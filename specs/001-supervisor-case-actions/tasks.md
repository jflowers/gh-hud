# Tasks: Supervisor Case Actions

**Input**: Design documents from `/specs/001-supervisor-case-actions/`
**Prerequisites**: plan.md (required), spec.md (required for user stories), research.md, data-model.md, contracts/

**Tests**: Included per plan.md Constitution Check IV strategy — unit, contract, and integration tests. Each story lists verification tests.

**Organization**: Tasks are grouped by user story to enable independent implementation and testing.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependencies)
- **[Story]**: Which user story this task belongs to (e.g., US1, US2, US3)
- Include exact file paths in descriptions

## Path Conventions

- Go hub/TUI/MCP: `internal/` and `cmd/gh-hud/` at repository root
- Proto contract: `proto/ghhud/v1/hub.proto`
- Generated proto: `internal/api/gen/ghhud/v1/`
- Android: `android/core/src/main/kotlin/` and `android/core/src/main/gen/`
- macOS: `macos/Sources/GHHudKit/` and `macos/Sources/GHHudKit/Gen/`
- Supervisor agent: `internal/dispatch/opencode/agents/hud-supervisor.md`

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Project initialization and basic structure

- [x] T001 Verify feature branch and design artifacts exist in `specs/001-supervisor-case-actions/spec.md`
- [x] T002 Verify Go 1.27.5, buf, and proto toolchain via `make proto-check` in `proto/ghhud/v1/hub.proto`
- [x] T003 Verify CI gate `make ci` readiness in `Makefile`

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: Core infrastructure that MUST be complete before ANY user story can be implemented

**⚠️ CRITICAL**: No user story work can begin until this phase is complete

- [x] T004 Define CaseActionKind enum, CaseAction message, Decision.actions field, ExecuteCaseAction and CancelPendingAction RPCs in `proto/ghhud/v1/hub.proto`
- [x] T005 Regenerate proto clients via `make proto` and verify `internal/api/gen/ghhud/v1/hub.pb.go`
- [x] T006 Implement CaseAction type, kind constants, ExecutionTier() and Validate() with allowlist guard per `data-model.md` `CaseAction.kind`, `CaseAction.label`, `CaseAction.repo`, `CaseAction.pr_numbers`, `CaseAction.run_id`, `CaseAction.job_name`, `CaseAction.comment`, `CaseAction.branch`, `CaseAction.check` in `internal/dispatch/supervisor_action.go`
- [x] T007 Update Decision validation (checkDecision) to enforce kind!=escalate empty actions and per-action Validate() per `data-model.md` `Decision.summary`, `Decision.options`, `Decision.actions`, `Decision.kind`, `Decision.facts` in `internal/dispatch/supervisor.go`
- [x] T008 Implement proto-to-dispatch conversion for CaseAction and Decision.actions per `data-model.md` `CaseAction.pr_numbers` in `internal/api/convert.go`
- [x] T009 Define ExecutionResult type and GitHub error mapping per `data-model.md` `ExecutionResult.status`, `ExecutionResult.result`, `ExecutionResult.case_id`, `ExecutionResult.action_index` in `internal/dispatch/supervisor_execute.go`
- [x] T010 [P] Extend Dispatcher fake GitHub client injection support in `internal/dispatch/supervisor_test.go`
- [x] T011 Verify storage JSON marshaling for Decision.actions with omitempty in `internal/dispatch/supervisor.go`
- [x] T064 Enforce owner-only caller authorization on ExecuteCaseAction and CancelPendingAction via the Hub trust boundary (PERMISSION_DENIED otherwise) with per-attempt audit attribution per FR-018 in `internal/api/server.go`

**Checkpoint**: Foundation ready - user story implementation can now begin in parallel

---

## Phase 3: User Story 1 — Execute Low-Risk Action On Tap (Priority: P1) 🎯 MVP

**Goal**: Turn prose suggestions into one-tap executions for rerun_workflow, post_comment, rerun_check, reinspect

**Independent Test**: Open escalated case with rerun_workflow or post_comment action, tap, verify GitHub state changes per spec US1 scenarios 1-2 and quickstart Scenario 3

### Tests for User Story 1

> **NOTE: Write these tests FIRST, ensure they FAIL before implementation**

- [x] T012 [P] [US1] Unit test for immediate-tier action index validation in `internal/dispatch/supervisor_execute_test.go`
- [x] T013 [P] [US1] Contract test for ExecuteCaseAction RPC shape in `internal/api/server_test.go`
- [x] T014 [US1] Integration test for low-risk tap flow with fake GitHub client in `internal/dispatch/supervisor_execute_test.go`

### Implementation for User Story 1

- [x] T015 [US1] Implement dispatch.ExecuteCaseAction entry with bounds and staleness checks returning typed sentinels (ErrUnknownCase, ErrIndexOutOfRange, ErrSuperseded, ErrInFlight) in `internal/dispatch/supervisor_execute.go`; thin authorized handler in `internal/api/server.go` maps sentinels to gRPC codes per AP-002/AP-003
- [x] T016 [US1] Implement immediate-tier dispatch routing for rerun_workflow, rerun_check, post_comment, reinspect in `internal/dispatch/supervisor_execute.go`
- [x] T017 [US1] Wire Snapshot.cases to expose decision.actions via GetSnapshot/Subscribe in `internal/hub/hub.go`
- [x] T018 [US1] Surface PR numbers on case card via pr_numbers per `data-model.md` `CaseAction.pr_numbers` in `internal/model/item.go`
- [x] T019 [US1] Handle backward-compat rendering when actions absent/empty per `data-model.md` `Decision.actions` in `internal/hub/hub.go`
- [x] T020 [US1] Add GitHub API error handling returning human-readable result per FR-017 in `internal/dispatch/supervisor_execute.go`

**Checkpoint**: US1 functional — low-risk actions execute via Hub RPC and return human-readable results

---

## Phase 4: User Story 2 — Undo Window For Potentially Disruptive Actions (Priority: P1)

**Goal**: Provide ~5 second cancel window for noop_push and dispatch before side effects commit

**Independent Test**: Tap noop_push or dispatch, verify cancel affordance ~5s, cancel prevents push, expiry commits per spec US2 and quickstart Scenario 4

### Tests for User Story 2

- [x] T021 [P] [US2] Unit test for PendingAction timer lifecycle in `internal/dispatch/supervisor_execute_test.go`
- [x] T022 [P] [US2] Contract test for CancelPendingAction RPC in `internal/api/server_test.go`

### Implementation for User Story 2

- [x] T023 [US2] Implement PendingAction transient state per `data-model.md` `PendingAction.case_id`, `PendingAction.action_index`, `PendingAction.action`, `PendingAction.expires_at`, `PendingAction.timer` in `internal/dispatch/supervisor_execute.go`
- [x] T024 [US2] Implement Hub-side deferred commit for noop_push and dispatch with pending_undo response in `internal/dispatch/supervisor_execute.go` (the thin handler in `internal/api/server.go` returns the pending_undo response verbatim)
- [x] T025 [US2] Implement CancelPendingAction handler in `internal/api/server.go` (RPC declared in `proto/ghhud/v1/hub.proto` by T004)
- [x] T026 [US2] Implement empty-commit push via bot token with branch-moved detection in `internal/dispatch/supervisor_execute.go`
- [x] T027 [US2] Implement dispatch routing to existing agent mechanism with rate-limit handling in `internal/dispatch/supervisor_execute.go`
- [x] T028 [US2] Add concurrent execution guard (first-tap-wins per FR-019 — strict `FAILED_PRECONDITION` rejection, no result-sharing) for same case_id:action_index in `internal/dispatch/supervisor_execute.go`

**Checkpoint**: US2 functional — undo-tier actions defer 5s, support cancellation, and commit on expiry

---

## Phase 5: User Story 3 — Supervisor Emits Structured Actions (Priority: P2)

**Goal**: Supervisor emits structured actions alongside human-readable options with one validation retry

**Independent Test**: Trigger supervisor on failing check, inspect decision for well-formed actions, verify retry on malformed per spec US3 and quickstart Scenario 2

### Tests for User Story 3

- [x] T029 [P] [US3] Unit test for CaseAction validation failures in `internal/dispatch/supervisor_action_test.go`
- [x] T030 [P] [US3] Integration test for supervisor prompt parsing with actions in `internal/dispatch/supervisor_run_test.go`

### Implementation for User Story 3

- [x] T031 [US3] Extend hud-supervisor.md prompt with third answer format per `contracts/supervisor-prompt.md` in `internal/dispatch/opencode/agents/hud-supervisor.md`
- [x] T032 [US3] Update supervisorBrief to append actions guidance in `internal/dispatch/supervisor_run.go`
- [x] T033 [US3] Update agentJSON parsing to unmarshal Decision with Actions array in `internal/dispatch/supervisor_run.go`
- [x] T034 [US3] Implement exactly-one validation retry with refused-answer prompt per FR-005 in `internal/dispatch/supervisor_run.go`
- [x] T035 [US3] Ensure no-action fallback yields empty actions list when supervisor cannot determine action in `internal/dispatch/supervisor_run.go`
- [x] T036 [US3] Verify backward-compat when actions absent per `data-model.md` `Decision.options` in `internal/dispatch/supervisor.go`

**Checkpoint**: US3 functional — supervisor emits typed actions with retry and backward-compatible fallback

---

## Phase 6: User Story 4 — View Actions Across All Surfaces (Priority: P2)

**Goal**: Actions render and execute consistently on Android, Mac TUI, and MCP

**Independent Test**: Create case with actions, verify each surface renders and executes per spec US4 and quickstart Scenarios 5-6

### Tests for User Story 4

- [x] T037 [P] [US4] Unit test for MCP hud_cases actions payload in `cmd/gh-hud/mcp_test.go`
- [x] T038 [P] [US4] Unit test for TUI caseLines keybind rendering in `internal/ui/view_test.go`
- [x] T039 [US4] Contract test for hud_case_action input validation in `cmd/gh-hud/mcp_test.go` (after T037; same file, sequential per MP-017)

### Implementation for User Story 4

- [x] T040 [US4] Render action chips below case summary in `android/core/src/main/kotlin/io/github/jflowers/ghhud/CaseRow.kt`
- [x] T041 [US4] Wire Android chip tap to ExecuteCaseAction RPC with undo affordance in `android/core/src/main/kotlin/io/github/jflowers/ghhud/CaseRow.kt`
- [x] T042 [US4] Render numbered keybinds adjacent to case line and handle 1-9 dispatch per FR-012 in `internal/ui/view.go`
- [x] T043 [US4] Show undo status line for pending_undo actions in `internal/ui/view.go`
- [x] T044 [US4] Implement hud_cases tool to return actions array in `cmd/gh-hud/mcp.go`
- [x] T045 [US4] Implement hud_case_action and hud_cancel_action tools delegating to Hub ExecuteCaseAction and CancelPendingAction in `cmd/gh-hud/mcp.go`
- [x] T046 [US4] Update MCP tool descriptions to mention executable actions in `cmd/gh-hud/mcp.go`
- [x] T047 [US4] Handle empty actions backward-compat in TUI in `internal/ui/view.go`
- [x] T048 [US4] Regenerate Android proto clients and verify `android/core/src/main/gen/`
- [x] T049 [US4] Regenerate macOS proto clients and verify `macos/Sources/GHHudKit/Gen/`

**Checkpoint**: All surfaces render and execute actions independently

---

## Phase 7: User Story 5 — Structural Suggestions Remain Read-Only (Priority: P3)

**Goal**: Structural operations never offered as executable actions — only as free-text suggestions

**Independent Test**: Produce escalation with structural suggestion, verify text-only with no button per spec US5 and quickstart Scenario 7

### Tests for User Story 5

- [x] T050 [P] [US5] Unit test for allowlist rejecting merge/close/branchProtection in `internal/dispatch/supervisor_action_test.go`
- [x] T051 [P] [US5] Integration test for structural-only case with empty actions in `internal/dispatch/supervisor_run_test.go`

### Implementation for User Story 5

- [x] T052 [US5] Enforce structural-operation allowlist per FR-008 in `internal/dispatch/supervisor_action.go`
- [x] T053 [US5] Ensure prompt excludes structural ops from actions per `contracts/supervisor-prompt.md` in `internal/dispatch/opencode/agents/hud-supervisor.md`
- [x] T054 [US5] Verify rendering shows suggestions as readable text with no buttons in `internal/ui/view.go`

**Checkpoint**: Structural safety guaranteed — no destructive action is one-tap executable

---

## Phase 8: Polish & Cross-Cutting Concerns

**Purpose**: Improvements affecting multiple user stories

- [x] T056 Audit emission for every ExecuteCaseAction and CancelPendingAction attempt (accepted or rejected; coalesced repeat rejections carry a bounded counter) per the AuditEntry schema in data-model.md in `internal/api/server.go`
- [x] T057 Validate FR-009 no auto-execution path exists in `internal/api/server.go`
- [x] T058 [P] Run quickstart.md end-to-end validation Scenarios 1-8 in `specs/001-supervisor-case-actions/quickstart.md`
- [x] T059 [P] Proto breaking check via make proto-check in `proto/ghhud/v1/hub.proto`
- [x] T060 Security hardening: validate case_id/action_index bounds, add the immediate-tier commit-time liveness re-check (FR-015), and enforce FR-017's field-allowlist sanitization in `internal/dispatch/supervisor_execute.go`
- [x] T061 [P] Create unbound-force/website tracking issues (blog; tutorial) for post-rollout case-actions coverage and website reference-doc updates for the new RPCs and MCP tools per spec.md Documentation Impact
- [x] T062 Documentation: update `README.md` with action chips, TUI keybinds, undo affordance, and the hud_case_action/hud_cancel_action MCP tools per spec.md Documentation Impact
- [x] T063 Documentation: add `CHANGELOG.md` entry (create file if absent) for case actions with a backward-compatibility note per spec.md Documentation Impact
- [x] T065 Persist AuditEntry records append-only to `StateDir/actions-audit.jsonl` with ≥90-day retention, a 1 MiB size cap with atomic tmp+rename rotation (never truncate in place), ≤4 KiB detail cap, and per-caller+case_id coalescing of rejected attempts (~1/minute with counter) per data-model.md in `internal/api/server.go`
- [x] T066 Handle unknown case_id: dispatch returns ErrUnknownCase in `internal/dispatch/supervisor_execute.go`, handler maps to `NOT_FOUND` per FR-015 in `internal/api/server.go`
- [x] T067 Handle out-of-bounds action_index: dispatch returns ErrIndexOutOfRange in `internal/dispatch/supervisor_execute.go`, handler maps to `OUT_OF_RANGE` per FR-015 in `internal/api/server.go`
- [x] T068 Handle superseded decisions (CaseFacts.equal): dispatch returns ErrSuperseded in `internal/dispatch/supervisor_execute.go`, handler maps to `FAILED_PRECONDITION` per FR-015 in `internal/api/server.go`
- [x] T069 Handle deleted run IDs (GitHub 404) with a not-found error result (`status: "error"`) per FR-017 in `internal/dispatch/supervisor_execute.go`
- [x] T070 Handle permission errors (GitHub 403) with a permission-denied error result (`status: "error"`) per FR-017 in `internal/dispatch/supervisor_execute.go`
- [x] T071 Handle rate limits (GitHub 429) with a rate-limited error result (`status: "error"`) per FR-017 in `internal/dispatch/supervisor_execute.go`
- [x] T072 Enforce the `len(actions) <= 9` hard ceiling at decision intake per data-model.md in `internal/dispatch/supervisor.go` and preserve the first nine TUI keybinds per FR-012 in `internal/ui/view.go`
- [x] T073 Handle noop_push branch drift and superseded decisions at undo-window expiry with re-validation per FR-010 in `internal/dispatch/supervisor_execute.go`

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (Phase 1)**: No dependencies - can start immediately
- **Foundational (Phase 2)**: Depends on Setup completion - BLOCKS all user stories
- **User Stories (Phase 3+)**: All depend on Foundational phase completion
  - User stories can then proceed in parallel (if staffed)
  - Or sequentially in priority order (P1 → P1 → P2 → P2 → P3)
- **Polish (Final Phase)**: Depends on all desired user stories being complete

### User Story Dependencies

- **User Story 1 (P1)**: Can start after Foundational (Phase 2) - No dependencies on other stories (seeded fixtures)
- **User Story 2 (P1)**: Can start after Foundational (Phase 2) - Builds on US1 plumbing but independently testable
- **User Story 3 (P2)**: Can start after Foundational (Phase 2) - Independent supervisor emission path
- **User Story 4 (P2)**: Can start after Foundational (Phase 2) - Requires Decision.actions shape; surfaces work independently
- **User Story 5 (P3)**: Can start after Foundational (Phase 2) - Requires allowlist guard

### Within Each User Story

- Tests (if included) MUST be written and FAIL before implementation
- Models before services
- Services before endpoints
- Core implementation before integration
- Story complete before moving to next priority

### Parallel Opportunities

- All Setup tasks marked [P] can run in parallel
- Foundational task T010 can run in parallel with T009-adjacent work (different file)
- Once Foundational phase completes, all user stories can start in parallel (if team capacity allows)
- All tests for a user story marked [P] can run in parallel
- Different user stories can be worked on in parallel by different team members
- Phase 4 Android (T040-T041) and TUI (T042-T043) and MCP (T044-T046) tasks parallelizable across surface owners
- Polish tasks T058, T059, T061 can run in parallel (different files)

---

## Parallel Example: User Story 1

```bash
# Launch all tests for User Story 1 together (if tests requested):
Task: "Unit test for immediate-tier validation in internal/dispatch/supervisor_execute_test.go"
Task: "Contract test for ExecuteCaseAction RPC in internal/api/server_test.go"

# Launch implementation after tests:
Task: "HubService handler in internal/api/server.go"
Task: "Immediate-tier routing in internal/dispatch/supervisor_execute.go"
Task: "Snapshot wiring in internal/hub/hub.go"
```

---

## Parallel Example: User Story 4

```bash
# Different surfaces can be worked on in parallel:
Task: "Android CaseRow chips in android/core/src/main/kotlin/io/github/jflowers/ghhud/CaseRow.kt"
Task: "TUI keybinds in internal/ui/view.go"
Task: "MCP hud_cases/hud_case_action in cmd/gh-hud/mcp.go"
```

---

## Implementation Strategy

### MVP First (User Story 1 Only)

1. Complete Phase 1: Setup
2. Complete Phase 2: Foundational (CRITICAL - blocks all stories)
3. Complete Phase 3: User Story 1
4. **STOP and VALIDATE**: Test User Story 1 independently per quickstart Scenario 3
5. Deploy/demo if ready

### Incremental Delivery

1. Complete Setup + Foundational → Foundation ready
2. Add User Story 1 (P1) → Test independently → Deploy/Demo (MVP!)
3. Add User Story 2 (P1) → Test independently → Deploy/Demo
4. Add User Story 3 (P2) → Test independently → Deploy/Demo
5. Add User Story 4 (P2) → Test independently → Deploy/Demo
6. Add User Story 5 (P3) → Test independently → Deploy/Demo
7. Each story adds value without breaking previous stories

### Parallel Team Strategy

With multiple developers:

1. Team completes Setup + Foundational together
2. Once Foundational is done:
   - Developer A: User Story 1 (Hub execution)
   - Developer B: User Story 2 (Undo window)
   - Developer C: User Story 3 (Supervisor prompt)
   - Developer D: User Story 4 (Android/TUI/MCP surfaces)
   - Developer E: User Story 5 (Safety guard)
3. Stories complete and integrate independently

---

## Notes

- [P] tasks = different files, no dependencies
- [Story] label maps task to specific user story for traceability
- Each user story should be independently completable and testable
- Verify tests fail before implementing
- Commit after each task or logical group
- Stop at any checkpoint to validate story independently
- Avoid: vague tasks, same file conflicts, cross-story dependencies that break independence
- Constrained fields: every `data-model.md` Entity.field is cited in its implementing task
- Task IDs are stable across review iterations (MP-016): appended IDs (T064+) never renumber earlier ones, so a phase may list non-consecutive IDs; within each phase, tasks are listed in ascending ID order

