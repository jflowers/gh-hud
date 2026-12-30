# Implementation Plan: Delegate Decisions by Kind

**Branch**: `259-delegate-decisions-by-kind` | **Date**: 2026-12-29 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from
`/specs/259-delegate-decisions-by-kind/spec.md` (issue #1035,
epic jflowers/gh-hud#1029).

## Summary

Replace the all-or-nothing `mode = "act"` with a per-kind
`[supervisor] delegate` allowlist. When configured, council-agreed
proposals for `link_fix` and `wrap_up` apply immediately; `epic_plan`
opens a 4-hour counted-time objection window in allowlisted repos
with no gates. Every delegated apply is gated by a live-facts
re-check and by per-repo daily (5) and per-case single-apply caps.
`supervisor pause` freezes all delegation durably, and any
never-delegable kind in `delegate` fails config load.

## Technical Context

**Language/Version**: Go 1.27 (go.mod)

**Primary Dependencies**:
- BurntSushi/toml for config
- chromedp/opencode and internal/lean harness for supervisor
  and council
- internal/epic for plan/gate detection
- internal/atomicfile for state writes
- cobra for `cmd/gh-hud`

**Storage**: Hub state directory on disk (cases.json,
decisions.json, council proposals.json, plus new delegation
state: daily counters, per-case stamps, pause flag, objection
windows). Every delegated apply — immediate `link_fix`/`wrap_up`
and `epic_plan` window elapse/approve — lands in the 258 durable
decision log (decisions-log.jsonl) through the existing
RecordDecision/recordRuleSettlementLocked capture with
SettledByCouncil, Settlement applied, so council-settled cases
stay visible in `gh-hud decisions`. All rewrites via atomicfile
temp-then-rename, mode 0600. Survives restart.

**Testing**: `go test -race -shuffle=on ./...`; `make ci`
(tidy, proto-check, lint, test, vuln). Coverage floor in CI
enforced, must not be lowered.

**Target Platform**: Linux hub (owner's machine), macOS/Android
clients via proto. Hub-only dispatch.

**Project Type**: CLI + hub service + clients (Go at root,
Swift in macos/, Kotlin in android/).

**Performance Goals**: Polling budget respected — reuse refresh
fetches before adding queries. Council fan-out bounded by
per-reviewer timeouts already configured.

**Constraints**: API additive only (constitution IV). No new
token scope. No naming in unbound-force/zero-dot-force orgs.
Config load must fail closed on bad delegate values.

**Scale/Scope**: Single hub state dir, one owner. Up to 5
delegated applies per repo per day; per-case stamp keyed.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1
design.*

| Principle | Check | Verdict |
|-----------|-------|---------|
| I. Owner Decides | Owner opts in via `delegate` list; `epic_plan` adds objection window with approve/object; `pause` is emergency brake. Replaces `mode=act` which was all-or-nothing. Cutting a release / approving epic still needs owner — never-delegable list enforced at load. | PASS |
| II. Never Lose Work | Delegation state (counters, stamps, windows, pause) is durable across restart and uses atomic writes. No checkout mutation beyond existing supervisor decision application. | PASS |
| III. Fail Closed, Say Why | Config refuses unknown/forbidden/empty/duplicate/non-string `delegate` entries with named error at load before any council runs. Facts re-checked before apply; stale facts = escalate with reason. Daily/per-case caps refuse with reason. | PASS |
| IV. One Hub, Many Clients | All delegation, caps, windows, pause live in hub. No client-side delegation logic. Proto additive — new state surfaces via existing snapshot path if needed. | PASS |
| V. Least Access | No new GitHub token scope. Validation before command/path/API URL. nameguard checked on user-controlled text. | PASS |
| VI. Tests Prove Behavior | Each FR and acceptance scenario maps to a test case that fails when code removed (including wiring, error paths, early returns). No timing-dependent tests; channel synchronization. | PASS |

No violations to justify; complexity tracking table not needed.

## Project Structure

### Documentation (this feature)

```text
specs/259-delegate-decisions-by-kind/
├── plan.md              # This file (/speckit.plan output)
├── research.md          # Phase 0 output
├── data-model.md        # Phase 1 output
├── quickstart.md        # Phase 1 output
├── contracts/           # Phase 1 output
│   └── config-delegate.md
└── tasks.md             # Phase 2 output (via /speckit.tasks)
```

### Source Code (repository root)

```text
internal/
├── config/
│   ├── config.go              # [supervisor] delegate, epic_plan_repos, validation
│   ├── config_test.go
│   └── supervisor_council_test.go # council config tests
├── dispatch/
│   ├── supervisor.go          # CaseFacts, Decision, case lifecycle
│   ├── supervisor_action.go   # CaseAction.Validate (wrap_up 1-5)
│   ├── supervisor_council.go  # councilVerdict, conveneCouncil
│   ├── supervisor_execute.go  # apply path
│   ├── supervisor_run.go      # supervisor kind dispatch (supKind*)
│   ├── decision_log.go        # 258 durable log: delegated applies record SettledByCouncil
│   ├── delegation.go          # NEW: per-kind gate, caps, re-check, pause
│   ├── delegation_state.go    # NEW: durable counters/stamps/windows/pause
│   ├── objection_window.go    # NEW: 08:00-20:00 counting, notify, approve/object
│   └── delegation_test.go     # NEW: exhaustive delegation tests
├── hub/
│   ├── hub.go / Backend       # hubtest.Fake updated
│   └── snapshot               # carry window/pause to clients if needed
└── cmd/gh-hud/
    └── main.go               # supervisor pause / supervisor resume

internal/proto/               # additive fields only, if needed
```

**Structure Decision**: Single-project Go layout as above.
New behavior goes in hub and hub.Backend; TUI/apps remain
clients (AGENTS.md rule, enforced by TestUIStaysAClient).

## Phases

### Phase 0: Research

See [research.md](research.md).

Outputs: All NEEDS CLARIFICATION resolved; decisions recorded
with rationale and alternatives.

### Phase 1: Design

See [data-model.md](data-model.md) for entities, validation,
state transitions; [contracts/config-delegate.md](contracts/config-delegate.md)
for config contract; [quickstart.md](quickstart.md) for
validation scenarios.

## Complexity Tracking

> Fill ONLY if Constitution Check has violations that must be
> justified

| Violation | Why Needed | Simpler Alternative Rejected Because |
|-----------|------------|-------------------------------------|
| — | — | — |
