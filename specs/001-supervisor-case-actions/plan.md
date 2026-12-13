# Implementation Plan: Supervisor Case Actions

**Branch**: `001-supervisor-case-actions` | **Date**: 2026-12-12
| **Spec**: [spec.md](spec.md)

**Input**: Feature specification from
  `/specs/001-supervisor-case-actions/spec.md`
  (GitHub issue #322)

## Summary

Escalated supervisor cases today render only a
summary and free-text options. The `Decision.options`
field is never surfaced as tappable UI on Android
`CaseRow`, TUI `caseLines`, or the MCP `hud_cases`
tool. This plan adds a structured, executable
`CaseAction` collection to `escalate` decisions so
that the supervisor's concrete suggestions (re-run
workflow, reinspect, post `/ok-to-test`, push a
no-op commit, dispatch an agent) become one-tap
actions. The supervisor prompt is extended to emit
the new format with a single validation retry, the
Hub exposes an `ExecuteCaseAction` endpoint, and
each surface renders and executes actions
independently.

## Technical Context

**Language/Version**: Go 1.27.5 (hub, TUI, MCP) plus
Kotlin/Android (Gradle) and Swift/Mac (Xcode) clients

**Primary Dependencies**:
Go — `connectrpc.com/connect` (Hub RPC),
`google.golang.org/protobuf` (Hub API), `buf` (proto
codegen), `github.com/charmbracelet/bubbletea` +
`lipgloss` (TUI), `github.com/modelcontextprotocol/go-sdk`
(MCP), `tailscale.com` (tailnet transport);
Android — `androidx`, Kotlin 2.x via `mise` + Gradle;
macOS — Swift 5.9+ via `macos/Sources/GHHudKit`

**Storage**: Filesystem in `StateDir`
(`cases.json`, `decisions.json`, `proposals.json`,
`actions-audit.jsonl` for execution audit entries)
for supervisor cases/decisions/proposals; no DB.
Proto messages (`proto/ghhud/v1/hub.proto`) are the
wire format for Hub ↔ clients.

**Testing**:
`go test -race -shuffle=on ./...` is the exact CI
command (`.github/workflows/ci.yml`, `make test`);
per go.md TC-005 the phase and pre-flight gates run
the same suite as `go test -race -count=1 -shuffle=on ./...`
(`-count=1` defeats test-result caching so a cached
pass never clears a gate). `golangci-lint run ./...`
(`make lint`), `make proto-check` (buf lint +
codegen freshness), `make ci` aggregates
`tidy proto-check lint test vuln`.
Android: `./gradlew lint testDebugUnitTest`,
macOS: `swift run GHHudChecks`.
Coverage via `-coverprofile` in CI; ratchet enforced
by uploaded baseline.

**Target Platform**: Linux server (hub / fleet),
Android 13+ (Kotlin), macOS 13+ (Swift), MCP
(any host that speaks the MCP SDK)

**Project Type**: Multi-surface platform — Go hub
service with TUI, Hub API (ConnectRPC), MCP server,
and native mobile/desktop clients sharing `proto/`

**Performance Goals**:
Low-risk action tap-to-result <5 s (SC-001);
undo-tier cancel affordance ~5 s (FR-010);
MCP `hud_case_action` latency within the same
budget as existing MCP tools (SC-007);
supervisor run timeout default 10 min unchanged

**Constraints**:
Actions MUST NOT auto-execute (FR-009);
structural operations MUST NOT be offered as actions
(FR-008); every GitHub API call MUST handle not-found,
permission-denied, and rate-limited as user-visible
errors (FR-017); proto wire format MUST NOT break
`master` clients (`proto-breaking` check); Hub owns
`StateDir` writes (needs `owns()` / `lock` guard);
  bot token MUST stay least-privilege scoped; side
  effects execute via typed API / argument-vector
  calls, never `sh -c` (FR-002); layering per
  AP-002/AP-003 — bounds, staleness
  (`CaseFacts.equal`), first-tap-wins, and undo
  window state live in `internal/dispatch` behind
  `ExecuteCaseAction`, and `internal/api/server.go`
  is a thin handler that authorizes callers and
  maps typed sentinel errors to gRPC codes.

**Scale/Scope**:
Single repo `jflowers/gh-hud`, ~158 files in
`internal/dispatch/`, ~16 files in `internal/api/`;
5 user stories / 19 FRs / 8 SCs; typically 1-3
actions per decision, TUI keybind cap at 9; 3 UI
surfaces plus MCP (FR-011..FR-013)

## Constitution Check

*GATE: Must pass before Phase 0 research.
Re-check after Phase 1 design.*

| Principle | Status | Notes |
|-----------|--------|-------|
| **I. Autonomous Collaboration** | PASS | `CaseAction` is a self-describing artifact. The Hub writes `cases.json` with `Decision` + `CaseAction[]`; Android, TUI, and MCP each consume `Snapshot.cases` / Hub RPC without synchronous coupling. Each carries producer identity (`by: "hud-supervisor"`), artifact type (`CaseAction`), and `Decided` timestamp. |
| **II. Composability First** | PASS | Each surface is independently installable. Android renders chips without TUI, TUI renders keybinds without Android, MCP returns actions without either. New `ExecuteCaseAction` and `hud_case_action` are additive; older clients ignore the repeated `CaseAction` field per proto3 open-set semantics. No hero requires another. |
| **III. Observable Quality** | PASS | New RPC and MCP tool MUST add JSON output (Hub's `ExecuteCaseActionResponse.result`, MCP tool's `result` string). Artifacts include provenance: `Decision.decided`, `Decision.by`, `CaseFacts`, `Proposal.log`. Quality claims (SC-001..SC-007) are backed by unit tests (`dispatch` supervisor tests), contract tests (proto / MCP tool), and integration tests (execution dispatch). SC-008 is an adoption proxy measured from the execution audit log (FR-018) — post-rollout telemetry explicitly not a pre-merge gate, recorded here as the accepted trade-off in place of a satisfaction survey Constitution III would otherwise reject. |
| **IV. Testability** | PASS — strategy defined below | Missing coverage strategy would be CRITICAL. Strategy: unit (pure action validation, routing dispatch with fake GitHub client injected via interface), contract (proto `CaseAction` round-trip, Hub `ExecuteCaseAction` endpoint, MCP `hud_cases`/`hud_case_action` schemas), integration (Android `CaseRow` chip render via `:core:test`, TUI `caseLines` keybind render, MCP end-to-end with fake Hub). No test requires live GitHub or network. Coverage ratchet enforced by existing `coverage.out` baseline. |
| **V. Security by Default** | PASS | New code MUST validate all external inputs before security-sensitive operations: `case_id` / `action_index` are bounds-checked against the live decision (FR-015); kind is closed enum validated before dispatch; `repo`, `runID`, `comment` lengths are bounded; GitHub calls use the existing bot-token scoped client. `ExecuteCaseAction`/`CancelPendingAction` enforce owner-only callers via the Hub's tailnet-identity trust boundary with `PERMISSION_DENIED` and per-attempt audit attribution (FR-018). No new dependency is introduced without necessity justification. CI pins remain SHA-pinned; no gate thresholds are changed. Supply-chain: `buf` and `govulncheck` stay version-pinned in `Makefile`. |

No violations requiring Complexity Tracking. Post-design
re-check (end of Phase 1) MUST repeat this gate.

## Project Structure

### Documentation (this feature)

```text
specs/001-supervisor-case-actions/
├── plan.md              # This file (/speckit.plan command output)
├── research.md          # Phase 0 output (/speckit.plan command)
├── data-model.md        # Phase 1 output (/speckit.plan command)
├── quickstart.md        # Phase 1 output (/speckit.plan command)
├── contracts/           # Phase 1 output (/speckit.plan command)
│   ├── hub-api.md       # ExecuteCaseAction RPC + CaseAction message
│   ├── mcp-tools.md     # hud_cases / hud_case_action tool contracts
│   └── supervisor-prompt.md  # Extended prompt answer format
└── tasks.md             # Phase 2 output (/speckit.tasks command)
```

### Source Code (repository root)

```text
internal/
├── dispatch/
│   ├── supervisor.go            # Case, Decision, CaseAction, checkDecision
│   ├── supervisor_run.go        # supervisor agent brief + askSupervisor
│   ├── supervisor_action.go     # NEW: CaseAction kind enum, validation,
│   │                            # per-kind param structs, structural-op guard
│   ├── supervisor_execute.go    # NEW: ExecuteCaseAction entry — per-case
│   │                            # lock, bounds, staleness (CaseFacts.equal),
│   │                            # first-tap-wins guard, undo window, and
│   │                            # dispatch (rerun, comment, noop_push,
│   │                            # dispatch, reinspect); typed sentinels
│   │                            # (ErrUnknownCase, ErrIndexOutOfRange,
│   │                            # ErrSuperseded, ErrInFlight)
│   └── opencode/agents/
│       └── hud-supervisor.md    # extended prompt (third answer format)
├── hub/
│   ├── hub.go                   # wiring: cases into Snapshot
│   └── commands.go              # supervisor proposal approve/reject
├── api/
│   ├── server.go                # thin authorized handler: parses, authorizes
│   │                            # (FR-018 trust boundary), maps dispatch
│   │                            # sentinels to gRPC codes (AP-002/AP-003)
│   ├── convert.go               # dispatch.Case ↔ proto Case/Decision/CaseAction
│   └── gen/ghhud/v1/            # regenerated from proto/
├── ui/                          # TUI: caseLines with numbered keybinds
└── model/
    └── item.go                  # (read-only consumer of dispatch types)

cmd/gh-hud/
└── mcp.go                       # hud_cases + hud_case_action/hud_cancel_action
                                 # tools — existing registration site (one
                                 # source of truth with tasks T044-T046);
                                 # handlers are thin delegations to the Hub
                                 # RPC paths per AP-007

proto/
└── ghhud/v1/hub.proto           # Decision.CaseAction + ExecuteCaseAction RPC

android/
└── core/src/main/
    ├── gen/                     # regenerated proto clients
    └── kotlin/.../CaseRow.kt    # chip render + execution call

macos/
└── Sources/GHHudKit/Gen/        # regenerated proto clients
    └── CaseView.swift           # case action list / key handling

README.md                        # MCP tool + TUI tables: chips, keybinds, undo affordance (T062)
CHANGELOG.md                     # created if absent: case-actions entry (T063)

tests/
├── contract/                    # (existing) proto-breaking, MCP schema
├── integration/                 # existing dispatch, hub, android :core:test
└── unit/                        # dispatch validation, execute routing
```

**Structure Decision**:
Single Go monorepo with `proto/` as the shared
contract. The feature touches `internal/dispatch`
(authoritative ownership), `proto/` (wire contract),
`internal/api` + `internal/hub` (Hub wiring),
`cmd/gh-hud/mcp.go` (MCP tool registration — the
existing site), and the two native clients'
rendering layers. No new top-level package is needed;
`supervisor_action.go` and `supervisor_execute.go`
keep the new concerns separate from the existing
`supervisor.go` / `supervisor_run.go` without
splitting the dispatcher.

## Complexity Tracking

No constitution violations. Table intentionally empty.

| Violation | Why Needed | Simpler Alternative Rejected Because |
|-----------|------------|-------------------------------------|
| — | — | — |
