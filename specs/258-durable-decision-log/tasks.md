# Tasks: Durable Decision Log

**Input**: Design documents from `/specs/258-durable-decision-log/`
**Prerequisites**: plan.md, spec.md, research.md, data-model.md, contracts/ (hub-api.md, cli.md, mcp.md)

**Tests**: Behavior changes require tests per Constitution VI; quickstart.md provides acceptance scenarios for independent story verification. Unit/integration tests listed where required.

**Organization**: Tasks grouped by user story for independent implementation and testing.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependencies)
- **[Story]**: Which user story this task belongs to (e.g., US1, US2, US3)
- Include exact file paths in descriptions

## Path Conventions

- Single Go module at repo root: `internal/`, `cmd/`, `proto/`
- Hub state dir: `StateDir/decisions-log.jsonl` via `internal/atomicfile`
- API: `proto/ghhud/v1/hub.proto`, `internal/api/`, generated `internal/api/gen/`

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Project initialization and prerequisites for blocking work

- [x] T001 Confirm branch `258-durable-decision-log` prerequisites and verify `make proto-breaking` passes before edits in `proto/ghhud/v1/hub.proto`
- [x] T002 [P] Verify Go toolchain and `make ci` baseline in repo root (tidy, proto-check, lint, test -race -shuffle, vuln) before changes
- [x] T003 [P] Verify existing `internal/atomicfile/atomicfile.go` Write discipline (temp+rename, mode 0600) and `StateDir` usage in `internal/dispatch/dispatch.go` for reuse in new log

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: Core storage, data model, proto, and conversion infrastructure that MUST be complete before ANY user story

**⚠️ CRITICAL**: No user story work can begin until this phase is complete

- [x] T004 Define `DecisionLogEntry` struct in `internal/dispatch/decision_log.go` implementing `data-model.md DecisionLogEntry.id` (ULID/uuid v4 unique), `data-model.md DecisionLogEntry.case_id` (kind|repo|check, ≤512 chars, no control chars/newlines), `data-model.md DecisionLogEntry.kind`, `data-model.md DecisionLogEntry.repo`, `data-model.md DecisionLogEntry.check`, `data-model.md DecisionLogEntry.facts` (CaseFacts prs/on_base/base_oid/stamp) per data-model.md DecisionLogEntry validation rules
- [x] T005 [P] Define `ProposalSnapshot` struct in `internal/dispatch/decision_log.go` implementing `data-model.md ProposalSnapshot.id`, `data-model.md ProposalSnapshot.summary` (≤300 chars clipped, sanitized), `data-model.md ProposalSnapshot.options` (≤5), `data-model.md ProposalSnapshot.actions` ([]CaseAction when present), `data-model.md ProposalSnapshot.kind`, `data-model.md ProposalSnapshot.by`
- [x] T006 [P] Define `Opinion` struct in `internal/dispatch/decision_log.go` implementing `data-model.md Opinion.model`, `data-model.md Opinion.text` (clipped to maxOpinionText 8000 runes, sanitized), `data-model.md Opinion.created_at`
- [x] T007 Define `Filter` query struct in `internal/dispatch/decision_log.go` implementing `data-model.md Filter.repo`, `data-model.md Filter.case_id`, `data-model.md Filter.since` (inclusive on decided_at), `data-model.md Filter.until` (inclusive), `data-model.md Filter.settled_by` (owner|council|rule), `data-model.md Filter.outcome` (unknown|check_passed), `data-model.md Filter.limit` (1..1000 default 100), `data-model.md Filter.offset` with 180-day window default (now-180d..now) per data-model.md Filter rules
- [x] T008 Implement storage path helper `decisionsLogPath(StateDir)` returning `StateDir/decisions-log.jsonl` with mode 0600 handling in `internal/dispatch/decision_log.go` per FR-013 and research.md Decision 1 (JSONL, additive)
- [x] T009 Implement JSONL append via `os.OpenFile(O_CREATE|O_APPEND|O_WRONLY, 0o600)` + Sync under dispatcher mutex and rewrite via `atomicfile.Write` (temp+rename) for outcome/retention/corruption compaction in `internal/dispatch/decision_log.go` per FR-013, research.md Decision 2 (durability discipline) and `internal/atomicfile/atomicfile.go`
- [x] T010 Implement read with corruption handling in `internal/dispatch/decision_log.go`: skip malformed lines, count warnings, log `fmt.Fprintf(os.Stderr, "decisions-log: skipping corrupt entry line %d: %v")`, preserve valid entries on next write per FR-015 and research.md Decision 6
- [x] T011 Implement decided_at monotonic guard in `internal/dispatch/decision_log.go` (if time.Now() < last entry decided_at use last.decided_at+1ns) and validation for `data-model.md DecisionLogEntry.decided_at` (not zero, RFC3339Nano UTC) and `data-model.md DecisionLogEntry.observed_at` (nil when outcome unknown) per data-model.md Validation and edge case clock backward
- [x] T012 Implement sanitizer `sanitizeDecisionText` reusing transcript/CI sanitizer pattern in `internal/dispatch/decision_log.go` (control-char stripping, bound enforcement) for fields `data-model.md DecisionLogEntry.brief`, `data-model.md DecisionLogEntry.proposal`, `data-model.md DecisionLogEntry.opinions` per FR-010 and research.md Decision 3; add fixture test proving raw secret (`ghp_`+36) never appears in file bytes
- [x] T013 Implement filtering semantics in `internal/dispatch/decision_log.go`: newest-first, 180-day inclusive window on decided_at (`now-180d ≤ decided_at ≤ until`), conjunctive repo+case_id (disagree → empty, no error), run_ids ID-like validation without existence check per research.md Decision 7, FR-009, and data-model.md Filter rules
- [x] T014 Add additive proto messages `ListDecisionsRequest`, `DecisionLogEntry`, `ProposalSnapshot`, `Opinion`, `ListDecisionsResponse` and RPC `rpc ListDecisions(ListDecisionsRequest) returns (ListDecisionsResponse)` to `proto/ghhud/v1/hub.proto` per contracts/hub-api.md; no existing field repurposed (Constitution IV)
- [x] T015 Run `make proto` and verify `make proto-breaking` passes for additive `ListDecisions` in `proto/ghhud/v1/hub.proto` per plan.md and quickstart.md proto generation
- [x] T016 [P] Add conversions `DecisionLogEntryToPB`/`FromPB`, `ProposalSnapshotToPB`, `OpinionToPB`, `FilterToPB` and `ListDecisionsResponse` helpers in `internal/api/convert.go` following existing `SnapshotToPB` pattern in `internal/api/convert.go`
- [x] T017 Extend `hub.Backend` interface with `ListDecisions` method in `internal/hub/hub.go` and update `internal/hub/hubtest.Fake` in `internal/hub/hubtest/fake.go` to satisfy new interface

**Checkpoint**: Foundation ready - user story implementation can now begin

---

## Phase 3: User Story 1 — History Survives Case Close (Priority: P1) 🎯 MVP

**Goal**: Every settled decision remains readable after its case closes or facts change; history survives restarts

**Independent Test**: Open case `shared_failure|acme/app|ci` with prs=[40,41], propose, approve, close case (PRs no longer share failure), verify live `cases.json` no longer shows case but `ListDecisions` still contains entry with original facts `prs=[40,41]` and `base_oid=abc`; after `base_oid` moves to `def`, history retains original facts; hub restart retains entries (spec.md US1 AC1-3, quickstart.md US1)

- [x] T018 [US1] Implement `RecordDecision` settlement hook in `internal/dispatch/decision_log.go` called at settlement moment (approved/rejected/applied/different_choice) capturing `data-model.md DecisionLogEntry.applied` (nil when nothing applied) and `data-model.md DecisionLogEntry.run_ids` (IDs only, no copy of Epic/Pipeline/Prompt/PieceVerdict per FR-006 and data-model.md RunLink) plus `data-model.md DecisionLogEntry.settled_by` and `data-model.md DecisionLogEntry.settlement`
- [x] T019 [US1] Wire durable append into `supervise` approval path in `internal/dispatch/supervisor.go` (after `saveDecisionsLocked`) and into council/rule settlement path in `internal/dispatch/supervisor_run.go` (settle Approve/Reject) so intermediate supervisor retries do NOT create history entries per FR-007
- [x] T020 [US1] Ensure `pruneDecisions` in `internal/dispatch/supervisor.go` and `superviseRuns` in `internal/dispatch/supervisor_run.go` do NOT delete from `decisions-log.jsonl` when dropping live cases/decisions/proposals per FR-001; add guard test that closing case removes from `cases.json` but not from log
- [x] T021 [US1] Implement dispatcher load on startup `loadDecisionLogLocked` in `internal/dispatch/dispatch.go` (called from `New` after `loadDecisionsLocked`) reading `decisions-log.jsonl` with corruption skip and 180-day filter, so history survives restart per FR-013 and spec.md US1 AC3
- [x] T022 [US1] Implement `Hub.ListDecisions` handler in `internal/api/server.go` mapping to `dispatch.DecisionLog.List` with filtering semantics from T013; follower serves read path (matches Snapshot follower read) per contracts/hub-api.md and research.md Decision 7
- [x] T023 [US1] Add client helper `ListDecisions` in `internal/api/client.go` for CLI/MCP to call hub RPC per plan.md

**Checkpoint**: User Story 1 independently testable - history durability verified via `gh-hud decisions --json` before and after restart

---

## Phase 4: User Story 2 — Owner Verdict Is Recorded (Priority: P1)

**Goal**: Owner approval/rejection/different_choice is recorded with settled_by and settlement; history shows who settled and how

**Independent Test**: Approve proposal p-1 → entry records settled_by=owner settlement=approved with applied decision; reject p-2 → settled_by=owner settlement=rejected with no applied; owner applies different choice (link_fix vs escalate) → proposal + different_choice recorded (spec.md US2 AC1-3, quickstart.md US2)

- [x] T024 [US2] Implement owner settlement capture in `internal/dispatch/decision_log.go` recording `data-model.md DecisionLogEntry.settled_by=owner|council|rule` and `data-model.md DecisionLogEntry.settlement=approved|rejected|different_choice|applied` with distinct owner identity per FR-004 (owner override path distinct, Constitution I)
- [x] T025 [US2] Wire `ApproveProposal`/`RejectProposal` paths in `internal/hub/hub.go` to call durable log with owner verdict before applying decision in `internal/dispatch/supervisor_run.go`; ensure council settlement records settled_by=council and rule settlement settled_by=rule per FR-004 and spec.md SC-003
- [x] T026 [US2] Handle different_choice case in `internal/dispatch/decision_log.go` storing original `data-model.md DecisionLogEntry.proposal` (including options/summary/actions) plus owner's different `data-model.md DecisionLogEntry.applied` Decision per FR-003 and spec.md US2 AC3; retain opinions with model identifiers per FR-003
- [x] T027 [US2] Ensure rejected entries have nil applied per `data-model.md DecisionLogEntry.applied` and FR-005 (explicitly record nothing applied) in `internal/dispatch/decision_log.go`

**Checkpoint**: User Stories 1 AND 2 independently functional - owner verdict traceable via CLI/MCP

---

## Phase 5: User Story 3 — Browse and Filter Decisions (Priority: P1)

**Goal**: CLI `gh-hud decisions` and MCP `hud_decisions` list and filter with repo/case_id/since/until/settled_by/outcome/limit/offset newest-first within 180-day window

**Independent Test**: Seed entries across acme/app and acme/lib; `gh-hud decisions --repo acme/app` returns only acme/app; `--since 7d` returns last 7 days; MCP `hud_decisions` with case_id=shared_failure|acme/app|ci returns only that case reverse chronological; empty filter returns empty list no error (spec.md US3 AC1-4, quickstart.md Filters)

- [x] T028 [US3] Implement CLI command `gh-hud decisions` in `cmd/gh-hud/decisions.go` with flags `--repo`, `--case-id`, `--since` (duration or RFC3339), `--until`, `--settled-by`, `--outcome`, `--limit` (1..1000 default 100), `--offset`, `--json`, `--plain` per contracts/cli.md FR-011; parse since/until inclusive on decided_at with 180-day window default
- [x] T029 [US3] Implement plain output formatting in `cmd/gh-hud/decisions.go` (one line per entry newest first: `<decided_at> <case_id> <settled_by>/<settlement> <applied|no decision> [outcome]` plus repo/check/prs/brief/proposal/outcome lines) and empty result `no decisions matched` on stderr exit 0 per contracts/cli.md Output section
- [x] T030 [US3] Wire CLI to hub RPC via `internal/api/client.go` ListDecisions with hub follower behavior (read from local StateDir/decisions-log.jsonl when following) per contracts/cli.md Hub follower behavior
- [x] T031 [US3] Register CLI subcommand in `cmd/gh-hud/main.go` (add `decisions` command to root)
- [x] T032 [US3] Register read-only MCP tool `hud_decisions` in `cmd/gh-hud/mcp.go` with inputSchema repo/case_id/since/until/settled_by/outcome/limit/offset mapping 1:1 to ListDecisions RPC semantics per contracts/mcp.md FR-012; ensure no write operation offered
- [x] T033 [US3] Implement server handler for `ListDecisions` in `internal/api/server.go` enforcing conjunctive filters, newest-first, 180-day inclusive window, limit 1..1000 default 100 per contracts/hub-api.md Semantics; return `ListDecisionsResponse{entries, total, warnings}` with corrupt-line warnings

**Checkpoint**: User Stories 1,2,3 independently functional - users can find decisions via CLI and MCP

---

## Phase 6: User Story 4 — Outcome Becomes Visible Later (Priority: P2)

**Goal**: Decision outcome updates to check_passed when fix merges and check passes on main; observed_at set; reopen creates new entry

**Independent Test**: link_fix fix_pr=42 merges and lint passes on main → entry outcome=check_passed with observed_at; reopen same check creates new entry preserving original outcome; unreadable outcome returns unknown/absent never fabricated (spec.md US4 AC1-3, quickstart.md Outcome)

- [x] T034 [US4] Implement outcome observation hook in `internal/hub/hub.go` after refresh detecting when `base_failing` no longer contains check and base_oid advanced past decision's `data-model.md DecisionLogEntry.facts.base_oid`; update matching entry with `data-model.md DecisionLogEntry.outcome=check_passed` and `data-model.md DecisionLogEntry.observed_at=now` via atomicfile.Write rewrite per research.md Decision 4 and FR-008; no new GitHub fetch, reuse refresh data
- [x] T035 [US4] Ensure outcome defaults to `unknown`/absent until observed and is never guessed in `internal/dispatch/decision_log.go` per FR-008 and spec.md US4 AC3; ensure rewrite uses atomicfile discipline not append (avoid duplicate id)
- [x] T036 [US4] Handle reopen with same case_id creating new `data-model.md DecisionLogEntry.id` with new decided_at while original entry keeps its outcome in `internal/dispatch/decision_log.go` per data-model.md State Transitions and spec.md US4 AC2
- [x] T037 [US4] Verify outcome updates do not extend retention (decided_at governs 180-day window, observed_at never extends) in `internal/dispatch/decision_log.go` per Assumption and research.md Decision 5

**Checkpoint**: User Stories including outcome loop closed - outcome visible within one hub refresh cycle (SC-007)

---

## Phase 7: User Story 5 — Retention and Redaction (Priority: P2)

**Goal**: 180-day inclusive retention with lazy filter and eager compaction; secrets redacted same as transcripts same redactor verbatim

**Independent Test**: Entry decided now-181d not returned and MAY be pruned; now-180d returned inclusive; brief containing ghp_ +36 'a's stored redacted never raw; storage not growing unbounded (spec.md US5 AC1-3, quickstart.md Retention & redaction, SC-005, SC-008)

- [x] T038 [US5] Enforce 180-day inclusive retention in `internal/dispatch/decision_log.go`: lazy filter never returns `decided_at < now-180d` and eager compaction on writes when file exceeds 100 entries past window rewrites via atomicfile.Write deleting expired lines per research.md Decision 5 and FR-009; observed_at does not extend retention
- [x] T039 [US5] Implement redaction reuse in `internal/dispatch/decision_log.go` using same redactor transcript uses (control-char stripping, bound enforcement via sanitizeDecisionText from T012) for `data-model.md DecisionLogEntry.brief`, proposal summary/options, opinions text, and Decision summary/options per FR-010; verify raw secret never written to disk via byte scan of `decisions-log.jsonl`
- [x] T040 [US5] Handle edge cases in `internal/dispatch/decision_log.go`: repo+case_id disagree → empty set no error per research.md Decision 7; run_id no longer in Snapshot.runs still valid link showing expired; same case reopen new entry (T036) verified; clock backward already handled in T011
- [x] T041 [US5] Verify performance target SC-004: `gh-hud decisions` and `hud_decisions` complete <2s for 10k entries (~1-4KB each) with in-memory newest-first load (<40MB) in `internal/dispatch/decision_log.go` per plan.md Performance Goals and data-model.md Storage Mapping
- [x] T042 [US5] Verify SC-005 and SC-006: no stored bytes contain secret that transcript redactor would redact (fixture check), and no log entry stores Epic/Pipeline/Prompt/PieceVerdict inline (JSON keys exclude those four, only run_ids) per FR-006 in `internal/dispatch/decision_log.go`

**Checkpoint**: All user stories independently functional with retention and redaction guarantees

---

## Phase 8: Polish & Cross-Cutting Concerns

**Purpose**: Documentation, validation, and quality gates

- [ ] T043 Update `README.md` with `gh-hud decisions` usage under CLI reference, noting 180-day retention and redaction behavior per spec.md Documentation Impact
- [ ] T044 Add `[Unreleased]` entry in `CHANGELOG.md` describing durable log, new CLI command, and new MCP tool per spec.md Documentation Impact
- [ ] T045 Document MCP tool `hud_decisions` filter parameters and read-only note in relevant docs (e.g., `cmd/gh-hud/mcp.go` comment and README MCP section) per spec.md Documentation Impact
- [ ] T046 Run quickstart.md validation suite: empty log empty list, seed data US1 AC1-2, owner verdict US2, filters US3, outcome US4, retention/redaction US5, corruption resilience, edge cases (reopen, clock backward, repo+case_id disagree, follower read, expired run, long brief chunk boundary) in repo root
- [ ] T047 Ensure `make ci` (tidy, proto-check, lint, test -race -shuffle, vuln), `make proto-breaking`, `make mac-check`, `make android` remain green after changes per AGENTS.md and Constitution VI
- [ ] T048 Verify TestUIStaysAClient enforcement: new behavior in `hub.Backend` with `hub/hubtest.Fake` updated; no direct GitHub token storage; state files atomic 0600; GitHub budget unchanged (polling reuse) per AGENTS.md easy-to-break rules

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (Phase 1)**: No dependencies - can start immediately
- **Foundational (Phase 2)**: Depends on Setup completion - BLOCKS all user stories
- **User Stories (Phase 3+)**: All depend on Foundational phase completion
  - User stories can then proceed in parallel (if staffed) but sequential priority recommended: US1 → US2 → US3 (all P1) → US4 → US5 (P2)
  - Each story is independently testable via quickstart.md scenarios
- **Polish (Final Phase)**: Depends on all desired user stories being complete

### User Story Dependencies

- **User Story 1 (P1) - History Survives**: Can start after Foundational - No dependencies on other stories; provides durable append primitive for all later stories
- **User Story 2 (P1) - Owner Verdict**: Depends on US1's `RecordDecision` hook existing; independently testable once wired but needs US1's log to persist verdicts
- **User Story 3 (P1) - Browse/Filter**: Depends on Foundational proto/convert/hub.Backend and US1/US2 having data to filter; read path (ListDecisions, CLI, MCP) can be implemented in parallel with US2's settlement capture given shared foundation
- **User Story 4 (P2) - Outcome**: Depends on US1's entry with facts.base_oid and hub refresh data; can start after Foundational but benefits from US1's facts persistence
- **User Story 5 (P2) - Retention/Redaction**: Depends on Foundational read/write with 180-day window and redactor; can be validated in parallel with US3/US4 but retention compaction needs durable log existing

### Within Each User Story

- Models before services before endpoints (Foundational covers models)
- Core log write before prune guards before load-on-restart
- Settlement capture before outcome observation
- Filter logic before CLI/MCP wiring
- Tests written to fail before implementation per Constitution VI

### Parallel Opportunities

- **Setup**: T002 and T003 can run in parallel (different checks: proto-breaking vs ci baseline vs atomicfile review)
- **Foundational**: T005 and T006 can run in parallel (different structs: ProposalSnapshot vs Opinion); T008, T014 are parallelizable after T004-T007 definitions
- **After Foundation**: US1, US3's proto/client wiring, and US5's redaction can be worked in parallel by different developers (different files: `internal/dispatch/decision_log.go` settlement hook vs `internal/api/server.go` ListDecisions vs `cmd/gh-hud/mcp.go`)
- **US3**: T028 (CLI) and T032 (MCP) can run in parallel (different files: `cmd/gh-hud/decisions.go` vs `cmd/gh-hud/mcp.go`)
- **Polish**: T043, T044, T045 documentation updates can run in parallel after implementation complete

---

## Parallel Example: User Story 3

```bash
# Foundational already done - launch US3's independent surfaces in parallel:
Task: "Implement CLI command gh-hud decisions in cmd/gh-hud/decisions.go"
Task: "Register read-only MCP tool hud_decisions in cmd/gh-hud/mcp.go"
Task: "Implement server handler for ListDecisions in internal/api/server.go"

# Models within foundation in parallel:
Task: "Define ProposalSnapshot struct in internal/dispatch/decision_log.go"
Task: "Define Opinion struct in internal/dispatch/decision_log.go"
```

---

## Implementation Strategy

### MVP First (User Story 1 Only)

1. Complete Phase 1: Setup (T001-T003)
2. Complete Phase 2: Foundational (T004-T017) - storage, data model, proto, conversions, hub.Backend
3. Complete Phase 3: User Story 1 (T018-T023) - durable append, prune guard, load-on-restart, ListDecisions read path
4. **STOP and VALIDATE**: Test US1 independently via quickstart.md (approve case, close case, verify history retains facts, restart hub)
5. Deploy/demo if ready - core defect fixed (SC-001)

### Incremental Delivery

1. Setup + Foundational → Foundation ready
2. Add US1 → Test independently → MVP! (history survives case close)
3. Add US2 → Test independently → Owner verdict traceable (SC-002)
4. Add US3 → Test independently → Browse/filter via CLI+MCP (SC-004)
5. Add US4 → Test independently → Outcome visibility (SC-007)
6. Add US5 → Test independently → Retention+redaction enforced (SC-005, SC-008)
7. Polish → Full validation including edge cases and `make ci` / `make proto-breaking`

### Parallel Team Strategy

With multiple developers after Foundational:

- Developer A: US1 (history) + US4 (outcome observation)
- Developer B: US2 (owner verdict) + US5 (retention/redaction)
- Developer C: US3 (CLI + MCP + hub RPC)

Stories complete and integrate independently via shared `internal/dispatch/decision_log.go` API.

---

## Notes

- [P] tasks = different files, no dependencies
- [Story] label maps task to specific user story for traceability (US1..US5)
- Each user story independently completable and testable via quickstart.md
- Data-model.md constrained fields cited explicitly with `data-model.md Entity.field` in implementing tasks (T004-T007, T018, T024, T036 etc.)
- Verify tests fail before implementing (Constitution VI)
- Commit after each task or logical group
- Stop at any checkpoint to validate story independently
- Avoid: vague tasks, same file conflicts without coordination, cross-story dependencies that break independence
- Clients only talk to hub: new behavior in `hub.Backend` + `hubtest.Fake` updated; `TestUIStaysAClient` enforced
- Clients/hubs upgrade separately: proto additive only, never repurpose fields
- New API fields need four things: proto field, convert.go line, non-zero round-trip test, `make proto`
- Validate values before command/path/API URL; write state atomically (0600); watch GitHub budget

