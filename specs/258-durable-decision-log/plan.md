# Implementation Plan: Durable Decision Log

**Branch**: `258-durable-decision-log` | **Date**: 2026-12-28 | **Spec**: [spec.md](./spec.md) (REV 482580AC)
**Input**: Feature specification from `specs/258-durable-decision-log/spec.md` — issue #1032 durable history, part of epic jflowers/gh-hud#1029

## Summary

Prune and supervisor flows delete live state (`decisions.json`, `proposals.json`, in-memory `CaseFacts`). This feature adds an append-only durable log `decisions-log.jsonl` in `StateDir` that records every settled decision at settlement time and retains it 180 days. Storage uses `atomicfile.Write` for rewrites (outcome updates, retention prune) and direct `O_APPEND` for appends under the dispatcher mutex. Hub API (`ListDecisions`) is additive, CLI `gh-hud decisions` and MCP `hud_decisions` filter on same semantics (newest-first, 180-day inclusive window), and the transcript/secret redactor pattern is reused verbatim for any untrusted text fields. Outcome (`check_passed`) is patched in-place when the fix PR merges and main's check passes; corrupted lines are skipped with a warning and never overwrite valid history.

## Technical Context

**Language/Version**: Go 1.25+ (repo `go.mod` 1.25; CI uses 1.27) — no new runtime.

**Primary Dependencies**: `internal/dispatch` (cases, decisions, supervisor runs), `internal/hub` (Backend, Snapshot fan-out), `internal/api` (HubService `connectrpc.com/connect` over ConnectRPC), `internal/atomicfile` (durable rename discipline, 0o600), `proto/ghhud/v1/hub.proto` + `make proto` pipeline, `cmd/gh-hud` CLI (cobra-style subcommands), `cmd/gh-hud/mcp.go` MCP tool registration.

**Storage**: Hub StateDir additive file `decisions-log.jsonl` (JSON Lines, one entry per line). Append via `os.OpenFile(O_CREATE|O_APPEND|O_WRONLY, 0o600)`, rewrites (outcome, retention, corruption compaction) via `atomicfile.Write(path, buf)`. 300-line histories elsewhere kept in-memory; this log is durable across restarts. No DB.

**Testing**: `go test ./...` with `internal/dispatch/*_test.go` patterns, `internal/api/convert_test.go` for proto round-trips, `internal/hub/*_test.go`. Required `make proto-breaking` and `make proto` for additive RPC.

**Target Platform**: Linux hub binary (`gh-hud serve`), macOS/Linux clients (TUI + ConnectRPC), Android/Mac apps as read-only consumers (no change beyond Snapshot addition if any).

**Project Type**: CLI + headless hub service + ConnectRPC API + MCP sidecar.

**Performance Goals**: `gh-hud decisions` and `hud_decisions` complete in <2s for 10,000 entries (spec SC-004); hub refresh outcome patch <50ms; no extra GitHub API calls (outcome observed from existing refresh).

**Constraints**: Additive proto only (never repurpose fields) per repo rule; follower can serve read path; `gh` wrapper not bypassed; GitHub budget unchanged (polling reuse); 180-day window inclusive, decided_at is authority, observed_at never extends retention; outcome never guessed (unknown until observed).

**Scale/Scope**: Expected 1k-10k entries per hub instance within 180 days; entries ~1-4KB text-clipped; repo + case cardinality mirrors `Case.id = "kind|repo|check"`; single-writer (dispatcher mutex) — no new locking primitive assumed.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

- **I Owner Decides**: PASS — `settled_by=owner|council|rule` + `settlement=approved|rejected|different_choice|applied` recorded per FR-004; owner override path is distinct.
- **II Never Lose Work**: PASS — log is additive: `pruneDecisions`/`superviseRuns` changes do not delete from log (FR-001); append-only + atomic rewrites; corrupted lines skipped, not dropped (FR-015).
- **III Fail Closed**: PASS — outcome defaults unknown/absent until observed (FR-008); malformed case_id/filter handling returns empty set, not guessed success.
- **IV Composability**: PASS — additive RPC `ListDecisions`, CLI `decisions`, MCP `hud_decisions` share same filter struct; no client breakage.
- **V Least Access**: PASS — redaction uses existing transcript/CI-detail sanitizer reused verbatim (FR-010); MCP tool read-only; hub auth unchanged (owner read path, follower serves reads).
- **VI Observable Quality**: PASS — `make ci` (tidy, proto-check, lint, test -race -shuffle, vuln), `make proto-breaking`, coverage floors retained.

No gate violations — no escalation required.

## Project Structure

### Documentation (this feature)

```text
specs/258-durable-decision-log/
├── spec.md               # Feature spec (issue #1032)
├── plan.md               # This file (/speckit.plan command output)
├── research.md           # Phase 0 output
├── data-model.md         # Phase 1 output
├── quickstart.md         # Phase 1 output
├── contracts/
│   ├── hub-api.md        # additive ListDecisions RPC contract
│   ├── cli.md            # gh-hud decisions CLI contract
│   └── mcp.md            # hud_decisions MCP tool contract
└── tasks.md              # Phase 2 output (NOT created by /speckit.plan)
```

### Source Code (repository root)

```text
internal/
├── dispatch/
│   ├── supervisor.go         # writeCases, supervise, pruneDecisions — add durable append hook
│   ├── supervisor_run.go     # superviseRuns, settle (Approve/Reject) — add log call
│   ├── supervisor_action.go  # CaseAction validation — referenced, not changed
│   ├── decision_log.go       # NEW: DecisionLog, Entry, Filter, storage, redaction call
│   └── dispatch.go           # Dispatcher wiring: StateDir, load/save helpers
├── hub/
│   ├── hub.go                # Backend impl: ListDecisions, outcome observation hook
│   └── transcript.go         # sanitizer/redactor reference — reused, not copied
├── api/
│   ├── server.go             # HubService handlers — add ListDecisions
│   ├── convert.go            # SnapshotToPB / PB conversions — add log conversions
│   └── client.go             # client helper for ListDecisions
├── atomicfile/
│   └── atomicfile.go         # Write (existing, reused)
proto/ghhud/v1/
└── hub.proto                 # additive DecisionLogEntry + ListDecisions messages/RPC
cmd/gh-hud/
├── main.go                   # CLI wiring — add `decisions` subcommand
├── decisions.go              # NEW: decisions command (repo, case_id, since, until, limit)
└── mcp.go                    # register hud_decisions tool (read-only)
```

**Structure Decision**: Single Go module layout preserved; new file `internal/dispatch/decision_log.go` isolates storage + filtering + redaction so dispatch/hub remain orchestration-only. No new top-level packages.

## Complexity Tracking

> Fill ONLY if Constitution Check has violations that must be justified

| Violation | Why Needed | Simpler Alternative Rejected Because |
|-----------|------------|--------------------------------------|
| — | — | — |
