---
description: "Task list for delegate-decisions-by-kind"
---

# Tasks: Delegate Decisions by Kind

**Input**: Design documents from `/specs/259-delegate-decisions-by-kind/`
**Branch**: `259-delegate-decisions-by-kind` | **Date**: 2026-12-29
**Prerequisites**: plan.md, spec.md, research.md, data-model.md, contracts/config-delegate.md, quickstart.md

**Tests**: Tests are included per constitution VI — every behavior needs a test that fails without it, including wiring, error paths, and early returns. No timing-dependent tests (injected clock/channel sync).

**Organization**: Tasks grouped by user story to enable independent implementation and testing. P1 stories are MVP; P2 stories are safety caps and pause.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependencies on incomplete tasks in group)
- **[Story]**: Which user story this task belongs to (e.g., US1, US2)
- Include exact file paths in descriptions

## Path Conventions

- Go single-project at repo root: `internal/config/`, `internal/dispatch/`, `internal/hub/`, `cmd/gh-hud/`, `proto/`
- State files under hub state directory via `atomicfile.Write` (temp file then rename, mode 0600)
- Tests live alongside code: `*_test.go`

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Confirm baseline and scaffold delegation file structure per plan.md Project Structure

- [x] T001 Verify baseline passes `make ci` (tidy, proto-check, lint, test, vuln) on current branch before changes in repo root
- [x] T002 Create delegation scaffolding files `internal/dispatch/delegation.go`, `internal/dispatch/delegation_state.go`, and `internal/dispatch/objection_window.go` with package headers and build tags per plan.md
- [x] T003 Document storage layout constants (`delegation_counters.json`, `delegation_cases.json`, `delegation_pause.json`, `delegation_windows.json`) in `internal/dispatch/delegation_state.go` per data-model.md Storage Layout (FR-023)

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: Core types and testable infrastructure that MUST be complete before ANY user story — constitution II (durable atomic writes), IV (hub-only), VI (injectable clock)

**⚠️ CRITICAL**: No user story work can begin until this phase is complete

- [x] T004 Define `DelegationConfig` struct fields in `internal/config/config.go` (`delegate []string`, `epic_plan_repos []string`, `objection_window time.Duration`) with TOML tags and defaults per data-model.md `DelegationConfig.delegate` (FR-001), `DelegationConfig.epic_plan_repos` (FR-009), `DelegationConfig.objection_window` (FR-010) — default `delegate=[]`, `objection_window=4h`
- [x] T005 Define never-delegable blocklist constants and case-insensitive substring matcher in `internal/config/config.go` per data-model.md `NeverDelegableKind` and research.md R-03 — members: release/publish/comment/ok-to-test/gate/threshold/permission/credential plus epic #1029 list, fail closed at `Load` (FR-004, FR-022)
- [x] T006 Define `ApplyGuard`, `DailyCounter`, and `ObjectionWindow`/`WindowState` types in `internal/dispatch/delegation.go` and `internal/dispatch/objection_window.go` per data-model.md `ApplyGuard.dailyCount` (FR-015/017), `ApplyGuard.lastApplied` (FR-016/018), `ApplyGuard.paused` (FR-019/020), `DailyCounter.day`/`count` (FR-017), `ObjectionWindow.id`/`epicRef`/`repo`/`planHash`/`openedAt`/`countedDuration`/`state`/`tzFallbackUTC`/`decision` (FR-010..013)
- [x] T007 Implement injectable `Clock` interface (`Now() time.Time`, `In(loc)`) and `TzLoader` helper wrapping `time.Local` with UTC fallback in `internal/dispatch/objection_window.go` per research.md R-07 and data-model.md `ObjectionWindow.tzFallbackUTC` to avoid timing-dependent tests (constitution VI)
- [x] T008 Implement `Fingerprint` helper `hash(sorted(prs)|on_base|base_oid|stamp)` and `DailyCounter` day-key `YYYY-MM-DD` in local TZ in `internal/dispatch/delegation.go` per data-model.md ApplyGuard Fingerprint (FR-014, FR-018) — `prs` sorted before hash to make ordering irrelevant

**Checkpoint**: Foundation ready — types, blocklist, clock injection, fingerprint, and storage constants compile; user story implementation can now begin

---

## Phase 3: User Story 1 — Choose Which Kinds Are Delegated (Priority: P1) 🎯 MVP

**Goal**: Owner lists which kinds council may settle via `[supervisor] delegate`; empty means none delegated, replacing all-or-nothing `mode="act"` (spec US1, FR-001..005, FR-022)
**Independent Test**: Edit config `delegate` value, reload via `config.Load`, verify `IsDelegable(kind)` allows only listed kinds; config with unknown/forbidden entry refuses load naming entry and position. Maps to quickstart.md §1-3.

### Implementation for User Story 1

- [x] T009 [US1] Implement `delegate` element validation at `config.Load` in `internal/config/config.go` — each entry MUST be non-empty string, unique, fail with `supervisor delegate[i] = "": want string` or duplicate error naming index per data-model.md `DelegationConfig.delegate` (FR-005) and contracts/config-delegate.md Validation
- [x] T010 [US1] Implement allowlist check for `delegate` in `internal/config/config.go` — value not in `{link_fix, wrap_up, epic_plan}` MUST fail `supervisor delegate[i] = "release": want one of link_fix, wrap_up, epic_plan` naming value and position per data-model.md `DelegationConfig.delegate` (FR-003) and contracts/config-delegate.md Allowed values — case-sensitive, `Link_Fix` is not delegable; runs after the T011 never-delegable check (FR-004), which fails first for forbidden values
- [x] T011 [US1] Implement never-delegable refusal at `Load` time in `internal/config/config.go` — any entry matching blocklist case-insensitive substring (release, publish, comment, ok-to-test, gate, threshold, permission, credential) MUST fail `never-delegable: cutting a release may not be delegated` before any council convenes per data-model.md `NeverDelegableKind` (FR-004, FR-022) and research.md R-03; runs before the T010 allowlist check (FR-003) so a value that is both unknown and forbidden fails with the never-delegable error
- [x] T012 [US1] Implement default-empty semantics in `internal/config/config.go` — absent, null, or `[]` MUST mean `IsDelegable(any) == false` and no proposal auto-applied per data-model.md `DelegationConfig.delegate` (FR-002); add `IsDelegable(kind string) bool` helper in `internal/dispatch/delegation.go` that reads `config.SupervisorConfig.Delegate` set
- [x] T013 [US1] Implement `epic_plan_repos` validation in `internal/config/config.go` — each entry `owner/name` matching `actionRepo` pattern, empty means no repo eligible for `epic_plan` per data-model.md `DelegationConfig.epic_plan_repos` (FR-009); invalid format MUST fail Load naming entry
- [x] T014 [US1] Implement `objection_window` parsing in `internal/config/config.go` — TOML string like `"4h"` parsed to `time.Duration`, MUST be >0, default 4h counted per data-model.md `DelegationConfig.objection_window` (FR-010); invalid duration MUST fail Load
- [x] T015 [US1] Add `mode="act"` precedence warning in `internal/config/config.go` — when `delegate` non-empty and `mode="act"` set, emit warning `delegate governs, mode act ignored` and let `delegate` govern per FR-025 and research.md R-02
- [x] T016 [P] [US1] Add config delegate unit tests in `internal/config/config_test.go` — cases: empty defaults to none, allowlisted kinds only (`link_fix` not `epic_plan`), unknown kind at position 1 fails, empty/duplicate/non-string at index fails, forbidden `release` at position fails, `epic_plan_repos` empty means none eligible; each test MUST fail when validation line removed (constitution VI)
- [x] T017 [P] [US1] Add IsDelegable contract tests in `internal/dispatch/delegation_test.go` — table: `delegate=[]` → none, `["link_fix","wrap_up"]` → those true/`epic_plan` false, `["epic_plan"]` → only that true; use injected config, no hub state

**Checkpoint**: US1 fully functional — config `Load` fail-closed with named errors, `IsDelegable` correct, tests pass `go test -race ./internal/config -run TestDelegate -count=1`

---

## Phase 4: User Story 2 — Delegated Link-Fix and Wrap-Up Apply on Agreement (Priority: P1)

**Goal**: When `delegate` includes `link_fix` or `wrap_up` and council verdict is `agreed` for proposal's choice, hub applies without owner; routine fixes no longer wait (spec US2, FR-006, FR-007)
**Independent Test**: Create `shared_failure` case `acme/app#42` with `link_fix` proposal, convene council `agreed`, verify PRs show `fix in #42`; `wrap_up` with PRs [10,11] tag v0.9.0 applies; 0 or 6 PRs via `Validate` fails; `escalate`/dissent does not apply. Maps to quickstart.md §4-6.

### Implementation for User Story 2

- [x] T018 [US2] Enforce `wrap_up` 1-5 PR bound in `internal/dispatch/supervisor_action.go` — `CaseAction.Validate` MUST return error `want 1 to 5 pr_numbers, got 0` per data-model.md `WrapUpAction.pr_numbers` (FR-007) and issue #632; 0 or 6+ MUST NOT apply, error bound stated
- [x] T019 [US2] Implement delegation gate routing for `link_fix`/`wrap_up` in `internal/dispatch/delegation.go` — `ShouldDelegate(kind, verdict, choice) bool` returns true only when `IsDelegable(kind)` and `verdict=="agreed"` for proposal's choice (FR-006); non-delegated kind escalated regardless of verdict (spec edge case)
- [x] T020 [US2] Wire delegated immediate-apply to existing paths in `internal/dispatch/supervisor_execute.go` and `internal/dispatch/supervisor_run.go` — `link_fix` via `applyDecisions` (sets `fix in #N` on grouped PRs), `wrap_up` via `release_wrapup.go` epic-open path (not generic `ExecuteCaseAction`) per research.md R-05; preserve `supKindCase`/`CaseActionWrapUp` vocab per research.md R-01; every delegated apply MUST land in the 258 durable decision log via the existing `recordRuleSettlementLocked` capture (`internal/dispatch/decision_log.go`, `internal/dispatch/supervisor_run.go`) with `SettledBy: SettledByCouncil`, `Settlement: applied` per 258 FR-004/FR-007 and spec Dependencies — council-settled cases stay visible in `gh-hud decisions`
- [x] T021 [US2] Ensure `escalate`/split council never delegates in `internal/dispatch/supervisor_council.go` — verdict `escalate` (dissent, timeout, invalid reply per `CouncilVerdictKind`) MUST NOT apply and MUST leave case for owner per data-model.md `CouncilDecision.verdict` (FR-006) and spec US2 #4
- [x] T022 [US2] Wire the facts re-check call into the Phase 4 apply path in `internal/dispatch/delegation.go` by invoking the T035 implementation as the single source of truth — do not duplicate the Fingerprint/sorted-`prs` logic here; any difference → refuse with reason `facts changed (prs base_oid stamp)` per data-model.md `ApplyGuard.liveFacts`/`proposalFacts` (FR-014); the full re-check logic lands in T035 (Phase 6)
- [x] T023 [US2] Add durable counter/stamp persist helpers for this phase's apply path in `internal/dispatch/delegation_state.go` — on successful apply increment `DailyCounter` and store `Fingerprint` via `atomicfile.Write(path, data)` mode 0600 under hub mutex per data-model.md Storage Layout `delegation_counters.json`/`delegation_cases.json` (FR-023) — full cap logic in Phase 6
- [ ] T024 [P] [US2] Add `Validate` unit tests in `internal/dispatch/supervisor_action_test.go` — wrap_up with 0 pr_numbers and 6 pr_numbers MUST error mentioning 1-5 bound per #632, 1 and 5 pass; verify `prs` repo `owner/name ≤100` and tag `vX.Y.Z` per data-model.md `WrapUpAction.repo`/`pr_numbers`/`tag` (FR-007)
- [ ] T025 [P] [US2] Add link_fix/wrap_up delegated apply integration tests in `internal/dispatch/delegation_test.go` — `link_fix` delegated agreed applies `fix in #42`, `wrap_up` delegated agreed applies epic to tag, `escalate`/dissent does not apply; use hub test harness with injected council verdict, assert exact refs and PR state per AGENTS.md test rules; assert the 258 decision log carries `settled_by=council` with `settlement=applied` for each delegated apply and carries nothing for escalate/dissent

**Checkpoint**: US2 fully functional — delegated `link_fix`/`wrap_up` apply on `agreed`, `Validate` enforces 1-5 bound, escalate stays with owner, `go test -race ./internal/dispatch -run TestDelegation -count=1` passes

---

## Phase 5: User Story 3 — Epic Plan Objection Window (Priority: P1)

**Goal**: Delegated `epic_plan` never applies immediately; council `agreed` opens 4h counted-time window (08:00-20:00 local) for owner to approve/object, with notification (spec US3, FR-008..013)
**Independent Test**: Propose epic plan with no gates in listed repo, convene council agreed, verify window opened, notification sent, counted hours correct, approve applies immediately, object closes without apply, gated plan or unlisted repo no window. Maps to quickstart.md §7-8.

### Implementation for User Story 3

- [ ] T026 [US3] Implement `epic_plan` open guards in `internal/dispatch/objection_window.go` — MUST open only when `IsDelegable("epic_plan")`, plan has no gates via `internal/epic.Plan` gate scan, repo in `epic_plan_repos` allowlist, council verdict `agreed` per data-model.md `ObjectionWindow.repo`/`state` (FR-008, FR-009); otherwise no window, leave for owner (spec US3 #5)
- [ ] T027 [US3] Implement window creation in `internal/dispatch/objection_window.go` — new `ObjectionWindow{id: "epicPlan|<repo>|<planHash>", epicRef, repo, planHash: hash(plan content), openedAt: clock.Now(), countedDuration: 4h (or config `objection_window`), state:"open"}` per data-model.md `ObjectionWindow.id`/`epicRef`/`planHash`/`openedAt`/`countedDuration`/`state` (FR-010)
- [ ] T028 [US3] Implement 08:00-20:00 counted-time evaluation in `internal/dispatch/objection_window.go` — `countedElapsed()` counts only hours where `t.In(loc).Hour() ∈ [8,20)`, off-hours do not advance; owner TZ via `time.Local`, if undetermined fallback UTC and set `tzFallbackUTC=true` auditable per data-model.md `ObjectionWindow.tzFallbackUTC` and research.md R-07 (FR-010, spec US3 #2, SC-006)
- [ ] T029 [US3] Implement owner notification on window open in `internal/hub/hub.go` and `internal/dispatch/objection_window.go` — via hub snapshot alert + configured notify path, naming epic, plan, and how to approve/object per contracts/config-delegate.md CLI matrix (FR-011); notify failure MUST NOT cancel window — log warning and keep counting (spec edge case)
- [ ] T030 [US3] Implement `approve` and `object` actions in `internal/dispatch/objection_window.go` and `cmd/gh-hud/main.go` — `gh-hud supervisor approve <window-id>` MUST apply plan immediately even before elapsed, `gh-hud supervisor object <window-id>` MUST close window without apply and record `decision: object + actor + timestamp` per data-model.md `ObjectionWindow.decision` (FR-012, FR-013); the approved apply MUST record a 258 decision-log entry (`SettledBy: SettledByCouncil`, `Settlement: applied`) via the existing capture in `internal/dispatch/decision_log.go`
- [ ] T031 [US3] Implement elapse evaluation on hub refresh/tick in `internal/dispatch/objection_window.go` — when `countedElapsed >= 4h` with no objection, transition `open → elapsed → applied` and apply plan per data-model.md `ObjectionWindow.state` State transitions (FR-013, spec US3 #6); no timer goroutine, reuse polling budget per research.md R-07; the elapsed apply MUST record a 258 decision-log entry (`SettledBy: SettledByCouncil`, `Settlement: applied`) via the existing capture in `internal/dispatch/decision_log.go`
- [ ] T032 [US3] Persist windows durably in `internal/dispatch/delegation_state.go` — `delegation_windows.json` via `atomicfile.Write` mode 0600 under `d.mu` per data-model.md Storage Layout (FR-023); survives restart per spec SC-012
- [ ] T033 [P] [US3] Add `supervisor windows` list command in `cmd/gh-hud/main.go` — `gh-hud supervisor windows` lists open windows per contracts/config-delegate.md CLI
- [ ] T034 [P] [US3] Add epic_plan window tests in `internal/dispatch/objection_window_test.go` — window opens for gateless listed repo agreed, not for gated plan or unlisted repo; approve applies immediately, object prevents apply, elapse after 4h counted applies; 08:00-20:00 crossing spans off-hours (opened 19:00 reaches 4h only after spanning next day); injected Clock, no sleep; approve and elapse applies record `settled_by=council` decision-log entries, object records none

**Checkpoint**: US3 fully functional — window opens only when guarded, counts correctly, notify sent, approve/object/elapse paths work; blocked by T012 `IsDelegable` and T008 Clock injection

---

## Phase 6: User Story 4 — Facts Re-Checked, Limits Enforced (Priority: P2)

**Goal**: Every delegated apply is bounded — facts re-checked at apply time, 5 per repo per calendar day, once per case until facts change — so stale/runaway council cannot change state silently (spec US4, FR-014..018)
**Independent Test**: Drive facts-change check, per-repo daily cap, per-case single-apply rule in isolation with injected clock; daylight-saving transition shifts with local TZ. Maps to quickstart.md §9.

### Implementation for User Story 4

- [ ] T035 [US4] Implement facts re-check immediately before any delegated apply in `internal/dispatch/delegation.go` — re-derive `liveFacts` (`prs`, `on_base`, `base_oid`, `stamp` per spec Assumptions), compare strict equality via `Fingerprint` hash with `prs` sorted; if differ MUST NOT apply and MUST leave for owner with reason per data-model.md `ApplyGuard.liveFacts` vs `proposalFacts` (FR-014, spec US4 #1, SC-007)
- [ ] T036 [US4] Enforce per-repo daily cap 5/day in `internal/dispatch/delegation.go` and `internal/dispatch/delegation_state.go` — `map[repo]DailyCounter` with `day: YYYY-MM-DD` in local TZ, `count` 0..5 per data-model.md `DailyCounter.day`/`count` and `ApplyGuard.dailyCount` (FR-015, FR-017); sixth for same repo same calendar day MUST NOT apply, keep for owner (spec US4 #2, SC-008); rollover resets to 0 (spec US4 #5)
- [ ] T037 [US4] Enforce per-case single-apply until facts change in `internal/dispatch/delegation.go` and `internal/dispatch/delegation_state.go` — `map[caseID]Fingerprint` via `hash(sorted(prs)|on_base|base_oid|stamp)` per data-model.md `ApplyGuard.lastApplied` (FR-016, FR-018); same facts second apply MUST be refused, facts change (e.g., prs [10,11]→[10,11,12]) MAY apply again (spec US4 #3-4, SC-009)
- [ ] T038 [US4] Handle concurrent-apply race atomically in `internal/dispatch/delegation.go` — evaluation order under hub mutex: `paused? → facts re-check → daily cap → per-case cap → apply → increment daily + store fingerprint → persist atomically`; two applies same second for same repo: second sees incremented count and respects cap per data-model.md ApplyGuard Evaluation order and research.md R-08 (spec edge case)
- [ ] T039 [P] [US4] Add cap and re-check tests in `internal/dispatch/delegation_test.go` — stale facts (prs/base_oid/stamp change) → no apply; sixth per repo per day → no apply; same case same facts → refused; facts change → allow once more; daily rollover via injected clock date boundary; DST transition uses `In(loc).Hour()` per tick so fall-back hour counts once, spring-forward skip does not count (spec edge case)

**Checkpoint**: US4 fully functional — all three guards enforced atomically with durable counters/stamps, tests pass deterministically

---

## Phase 7: User Story 5 — Pause Delegation and Refuse Forbidden Kinds (Priority: P2)

**Goal**: One command stops all delegation at once; hub refuses config trying to delegate never-delegable kind so sensitive operations never run without owner (spec US5, FR-019..022)
**Independent Test**: Set forbidden `release` in `delegate` → Load fails naming entry; run `supervisor pause` → delegation stops even for delegated kind agreed; resume restores only listed kinds; open window frozen while paused. Maps to quickstart.md §10.

### Implementation for User Story 5

- [ ] T040 [US5] Persist pause durably in `internal/dispatch/delegation_state.go` — `supervisor pause` writes `delegation_pause.json {paused:true, at: time}` via `atomicfile.Write` mode 0600 under `d.mu`; hub load reads it; restart MUST NOT clear pause per data-model.md Storage Layout `delegation_pause.json` and `ApplyGuard.paused` (FR-019, spec Assumptions)
- [ ] T041 [US5] Enforce pause blocks all applies in `internal/dispatch/delegation.go` — while `paused==true` every delegated kind behaves as non-delegated per data-model.md `ApplyGuard.paused` (FR-019); council `agreed` MUST NOT cause apply (FR-020 first half, spec US5 #4)
- [ ] T042 [US5] Freeze open objection windows while paused in `internal/dispatch/objection_window.go` — `countedElapsed` MUST NOT advance, state stays `open` frozen, `resume` continues where left off per data-model.md `ObjectionWindow.state` paused transition (FR-020 second half, spec edge case)
- [ ] T043 [US5] Implement `resume` in `cmd/gh-hud/main.go` and `internal/dispatch/delegation_state.go` — `gh-hud supervisor resume` (or config reload clearing pause) writes `paused:false`, re-enables delegation only for kinds currently in `delegate` per contracts/config-delegate.md CLI (FR-021, spec US5 #2)
- [ ] T044 [US5] Wire `supervisor pause`/`resume` CLI commands in `cmd/gh-hud/main.go` — add cobra commands `gh-hud supervisor pause` and `gh-hud supervisor resume` matching existing `cmd/gh-hud` patterns per contracts/config-delegate.md CLI and research.md R-09 (FR-019, FR-021)
- [ ] T045 [US5] Add pause tests in `internal/dispatch/delegation_test.go` — paused council-agreed delegated proposal MUST NOT apply; paused window does not advance via injected clock; resume restores only listed kinds; restart retains paused flag via file read

**Checkpoint**: US5 fully functional — emergency brake stops everything, resume bounded to `delegate`, windows frozen, pause durable

---

## Phase 8: Polish & Cross-Cutting Concerns

**Purpose**: Additive API, documentation, and full validation per constitution IV, VI and spec Documentation Impact

- [ ] T046 Expose delegation state to clients additively in `internal/hub/hub.go` and `proto/hud.proto` — add optional fields `delegationPause`, `objectionWindows` without changing existing field meanings per data-model.md Proto / Hub API (FR-024); regenerate via `make proto` and update `internal/api/convert.go` with round-trip test non-zero value
- [ ] T047 [P] Update `README.md` with new `[supervisor] delegate` section, allowed/never-delegable table, all five supervisor CLI commands (`pause`, `resume`, `approve <window-id>`, `object <window-id>`, `windows`), the three config keys (`delegate`, `epic_plan_repos`, `objection_window`), and objection window 08:00-20:00 counting rule per spec Documentation Impact
- [ ] T048 [P] Add `[Unreleased]` entry in `CHANGELOG.md` describing per-kind delegation, `wrap_up` 1-5 bound via `CaseAction.Validate`, epic-plan window, caps, pause, and config-load refusal per spec Documentation Impact
- [ ] T049 Validate all delegation state survives restart in `internal/dispatch/delegation_state_test.go` — write counters/stamps/pause/windows, simulate restart (reload from disk), assert unchanged per spec SC-012 (FR-023)
- [ ] T050 Run full quickstart validation — `go test -race -shuffle=on ./...` for scenarios 1-10 plus `make ci` and `make proto-breaking` must pass; Gaze CRAP gate `<15` and coverage floor not lowered (constitution VI, AGENTS.md); verify `TestUIStaysAClient` still passes (clients only talk to hub)

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (Phase 1)**: No dependencies — can start immediately
- **Foundational (Phase 2)**: Depends on Setup — BLOCKS all user stories; defines types, blocklist, clock injection, fingerprint that all stories use
- **User Stories (Phase 3-7)**: All depend on Foundational completion
  - US1 (Phase 3) is the config gate for the whole feature — without it delegation has no opt-in
  - US2 (Phase 4) immediate-apply depends on US1 `IsDelegable` and US4 caps/re-check guards; implement US4 before US2 integration or stub guards then refine
  - US3 (Phase 5) window depends on US1 `IsDelegable` + `epic_plan_repos` and US4 caps + Foundational clock
  - US4 (Phase 6) caps/re-check are safety caps required before any delegated apply is trustworthy; should be complete before US2/US3 are considered done
  - US5 (Phase 7) pause depends on US1 config refusal plus durable pause file; can be done after US1 but before US2/US3 apply checks respect pause
  - Recommend execution order: Phase 1 → Phase 2 → Phase 3 (US1) → Phase 6 (US4) → Phase 7 (US5) → Phase 4 (US2) → Phase 5 (US3) → Phase 8, or sequentially in priority order P1→P1→P1→P2→P2 if staffed singly with US4 merged into US2
- **Polish (Phase 8)**: Depends on all desired user stories being complete; proto additive check and docs

### User Story Dependencies

- **US1 (P1)**: Can start after Foundational — no dependencies on other stories; blocks all others
- **US2 (P1)**: Depends on US1 (IsDelegable) and US4 (facts re-check + caps) — should not be marked done until caps enforced
- **US3 (P1)**: Depends on US1 (IsDelegable + epic_plan_repos) and US4 (caps) and Foundational clock/TZ — otherwise independently testable
- **US4 (P2)**: Depends on Foundational (Fingerprint, DailyCounter, ApplyGuard) — no US dependencies but is prerequisite for US2/US3 correctness
- **US5 (P2)**: Depends on US1 (delegate list for resume) and Foundational (pause file) — independently testable, but pause must be checked before any US2/US3 apply

### Within Each User Story

- Models/types before validation before services before apply/integration
- Tests written to fail when code removed — delete line check per AGENTS.md
- No timing-dependent tests — injected Clock channel sync only
- Validate values before command/path/API URL; commit SHA 40 hex where used
- All file writes atomic temp-then-rename mode 0600 under hub mutex

### Parallel Opportunities

- Phase 1: no [P] tasks — T002 and T003 both touch `delegation_state.go`, so T003 runs after T002 (MP-017 different-files rule)
- Phase 2: T004 (config.go) and T006/T007 (dispatch files) can run in parallel — different files; T005 blocklist extends T004
- Phase 3 (US1): T016 and T017 can run in parallel — different files (`config.go` vs `*_test.go`); T016 is docs/warning, T017 is tests
- Phase 4 (US2): T024 and T025 can run in parallel — different files (`supervisor_action_test.go` vs `delegation_test.go`)
- Phase 5 (US3): T033 and T034 can run in parallel — CLI vs tests
- Phase 6 (US4): T039 tests can run parallel with T035-T038 implementations only after those files stabilized — but within T039, subtests parallel
- Phase 7 (US5): no [P] tasks — T045 runs sequentially after T040-T044, which its assertions depend on (MP-017)
- Once Foundational completes, US1 must complete first (it is the gate); US4/US5 can then proceed in parallel; US2/US3 after US4
- Different user stories can be worked on in parallel by different team members once Foundational + US1 done, respecting the dependency notes above

---

## Parallel Example: User Story 1

```bash
# Launch validation subtasks that touch different files:
Task: "T016 Add mode=act precedence warning in internal/config/config.go"
Task: "T017 Add config delegate unit tests in internal/config/config_test.go"

# After config.go changes, run:
go test -race ./internal/config -run TestDelegate -count=1 -shuffle=on
```

## Parallel Example: User Story 3

```bash
# After window logic lands:
Task: "T033 Add supervisor windows list command in cmd/gh-hud/main.go"
Task: "T034 Add epic_plan window tests in internal/dispatch/objection_window_test.go"
```

---

## Implementation Strategy

### MVP First (User Story 1 Only)

1. Complete Phase 1: Setup (T001-T003)
2. Complete Phase 2: Foundational (T004-T008) — CRITICAL, blocks all stories
3. Complete Phase 3: US1 (T009-T017) — config delegate allowlist with fail-closed validation
4. **STOP and VALIDATE**: Test US1 independently — `go test -race ./internal/config -run TestDelegate -count=1`; verify no `delegate` → none delegated, allowlisted kinds only, forbidden refuses
5. Demo: show config load errors naming entry and position

### Incremental Delivery

1. Setup + Foundational → Foundation ready
2. Add US1 → Test independently → Deploy/Demo (MVP: owner controls delegation)
3. Add US4/US5 → Test caps and pause → Demo emergency brake
4. Add US2 → Test link_fix/wrap_up delegated apply with Validate 1-5 and escalate stays → Demo routine fixes auto-settled
5. Add US3 → Test epic_plan window with 08:00-20:00 counting, approve/object/elapse → Demo gated plan safety
6. Polish → Proto additive, README/CHANGELOG, `make ci` green, coverage floor intact

### Parallel Team Strategy

With multiple developers, after Foundational + US1:

1. Team completes Setup + Foundational + US1 together
2. Once US1 done:
   - Developer A: US4 (caps/re-check) + US5 (pause)
   - Developer B: US2 (link_fix/wrap_up apply) — depends on A's caps, integrate once A lands
   - Developer C: US3 (objection window) — depends on A's caps + clock
3. Stories integrate independently; each checkpoint validates its story without breaking prior ones

---

## Notes

- [P] tasks = different files, no dependencies on incomplete tasks in group — per MP-017 all three must hold: different files, no prior dependency, no ordering constraint; tasks modifying same file MUST NOT both carry [P]
- [Story] label maps task to specific user story for traceability — per MP-020 SHOULD by user story
- Each user story independently completable and testable per its Independent Test criterion
- Verify tests fail before implementing — delete line and confirm failure per AGENTS.md Reviews
- Commit after each task or logical group; flip task to `[x]` immediately when verification passes (MP-019), never batch
- Phase headings in execution order with checkpoints that run test suite (MP-018) — next phase MUST NOT begin while checkpoint fails
- Constrained fields cite `data-model.md` and `Entity.field` explicitly — e.g., `DelegationConfig.delegate` (FR-001..005), `WrapUpAction.pr_numbers` (FR-007), `ObjectionWindow.state` (FR-010..013), `ApplyGuard.dailyCount` (FR-015/017), `DailyCounter.count` (FR-017), `ApplyGuard.paused` (FR-019/020)
- Avoid: vague tasks, same-file [P] conflicts, cross-story dependencies that break independence, lowering coverage floor or Gaze threshold to merge
- Constitution alignment: I Owner Decides (delegate opt-in, pause, objection window), II Never Lose Work (atomic 0600 durable state), III Fail Closed (Load refuses with reason, caps refuse with reason), IV One Hub Many Clients (all logic in hub/dispatch), V Least Access (no new token scope, validate before command/path), VI Tests Prove Behavior
