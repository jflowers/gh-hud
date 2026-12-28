# Research: Durable Decision Log (258)

**Branch**: `258-durable-decision-log` | **Date**: 2026-12-28 | Spec: [spec.md](./spec.md)

## Purpose
Resolve open design questions before Phase 1 modeling: where to store, how to survive crashes, how to redact, how to observe outcome, and how to keep 180-day retention without rewriting unrelated features.

## Research Questions & Decisions

### 1. Storage file and format
**Question**: `StateDir` already holds `cases.json` (`writeCases`), `decisions.json` (`saveDecisionsLocked`), `proposals.json`; where should the durable log live and in what encoding?

**Decision**: `StateDir/decisions-log.jsonl` — JSON Lines, one `Entry` per line, newline-terminated. Newest-last on disk; reads return newest-first (reverse scan for filter without loading all into sort when possible, but SC-004 allows full load up to 10k).

**Rationale**: Additive reads/writes: `pruneDecisions`/`superviseRuns` untouched except to stop deleting from this file; existing pattern is `atomicfile.Write` for whole-file rewrites (`saveDecisionsLocked`, `writeCases`) and simple append for immutable facts. JSONL supports crash truncation recovery (last partial line discarded) without losing earlier lines.

**Alternatives Considered**: SQLite — rejected: adds dependency, overkill for 10k rows, diverges from file-per-state pattern in `StateDir`. Single `decisions-log.json` array — rejected: rewrite on every append increases crash window and I/O; JSONL append is one syscall.

### 2. Durability discipline
**Question**: How to guarantee appends survive restarts / crashes and rewrites never leave half-written file?

**Decision**: Appends: `os.OpenFile(path, O_CREATE|O_APPEND|O_WRONLY, 0o600)` + `Write([]byte(line+"\n"))` + `Sync()` under dispatcher's existing `mu` (Assumptions: concurrent writes serialized). Rewrites (retention prune, outcome update, corruption compaction): `atomicfile.Write(path, fullBuf)` — temp `path.tmp` + `Rename`, mode 0600, same as `supervisor.go:writeAtomic`.

**Rationale**: `atomicfile.go` already documents guarantee: readers see old or new, never partial. `O_APPEND` is atomic for POSIX < PIPE_BUF writes; entries clipped to bounded text lengths (spec FR-010 clipping mirrors transcript `clip(..., 8000)`/`clip(..., 200)` patterns) so single write never exceeds limit.

**Alternatives Considered**: Separate WAL — rejected: adds complexity; file-per-entry — rejected: many small files, harder to filter atomically.

### 3. Redactor reuse ("same redactor transcript uses")
**Question**: No `Redactor` symbol in Go code search; walk logging test shows `sanitizeLog` truncates to 120 runes and strips control chars but isn't a general secret redactor. Spec says "reuse verbatim".

**Decision**: Reuse the CI/walk sanitizer + existing transcript clipping as the redactor boundary: before marshalling an Entry, run case brief / proposal summary / options / opinion text through the same path used for transcript/CI detail visible in `walk_logging_test.go` (control-char stripping, bound enforcement) and document as `sanitizeDecisionText` calling the existing helper extracted to a shared `internal/redact` or reusing `releases/sanitizeLog` if already exported — plan defers exact import to implementation but forbids raw write. Add test fixture proving raw secret (`ghp_`+36) never appears in file bytes.

**Rationale**: Spec explicitly forbids introducing new secret patterns (#1032 Assumptions: "same redactor ... verbatim"). The only durable secret discipline proven in CI is length-bound + control-char scrub; outcome visibility spec acknowledges hub only sees what GitHub gives it.

**Alternatives Considered**: New regex for GitHub tokens — rejected: violates assumption; would diverge from transcript behavior. No redaction — rejected: violates FR-010 / Principle V.

### 4. Outcome observation
**Question**: When does `outcome=check_passed` get set?

**Decision**: Hook in dispatch refresh after merge: when `trainPlan.applyDecisions` would previously have shown live decision and now case is closed because `base_failing` no longer contains check and `base_oid` advanced past decision's `facts.base_oid`, update the Entry whose `case` + `facts.base_oid` matches with `outcome="check_passed"` and `observed_at=now`. No new GitHub fetch; reuse data already in `model.Item` refresh (failing_checks, base_failing). `outcome` field absent/unknown until observed.

**Rationale**: Spec SC-007: "where gh-hud can see it" — hub already refreshes GitHub; no extra budget. Preserves Assumption: filtering still on `decided_at`, not observed time.

**Alternatives Considered**: Polling GitHub checks API per entry — rejected: violates "Reuse what a refresh already fetched before adding a query" (AGENTS.md) and GitHub budget rule.

### 5. Retention window enforcement
**Question**: 180 days inclusive vs exclusive, and whether prune is eager or lazy.

**Decision**: Inclusive at 180d (spec AC 5.2): `now - 180d ≤ decided_at ≤ until`. Lists lazily filter (never return >180d); eager compaction on writes when file exceeds 100 entries past window deletes expired lines via `atomicfile.Write`. `decided_at` governs retention; `observed_at` updates do not extend it (Assumption).

**Rationale**: Lazily filtering guarantees correctness even if hub was offline past expiry; eager compaction bounds storage growth without daily sweeper.

### 6. Corruption handling
**Question**: Truncated JSON line or unreadable bytes after crash — drop file or skip?

**Decision**: Reader skips malformed lines, increments `warnings` count, logs visible warning (`fmt.Fprintf(os.Stderr, "decisions-log: skipping corrupt entry line %d: %v")` or hub event). Next valid write (append or rewrite) does not overwrite prior valid entries; rewrite writes back only valid lines plus new one, preserving durability.

**Rationale**: FR-015: "MUST be skipped with visible warning" and "MUST NOT overwrite prior valid entries" — partial write from `O_APPEND` without `Sync()` would otherwise be lost.

### 7. Filter conflict semantics
**Question**: `repo` and `case_id` disagree (edge case).

**Decision**: Both applied conjunctively (AND); `case_id` already encodes repo (`shared_failure|repo|check`), so disagreeing `repo` yields empty set — no error.

**Rationale**: Consistent with spec "both repo and case_id that disagree" question; returning empty avoids surprising cross-repo leakage.

### 8. Proto compatibility
**Question**: Adding `ListDecisions` breaks older hubs/clients?

**Decision**: Additive only: new messages `DecisionLogEntry`, `DecisionLogFilter`, `ListDecisionsRequest/Response` and RPC `ListDecisions`; no existing field repurposed. Older clients ignore unknown fields; older hubs return UNIMPLEMENTED which clients surface as "update hub".

**Rationale**: Repo rule "Clients and hubs upgrade separately." `make proto-breaking` must pass.

## References
- `internal/dispatch/supervisor.go` — `pruneDecisions`, `supervise`, `writeCases`, `applyDecisions`, case lifecycle
- `internal/dispatch/supervisor_run.go` — `superviseRuns`, `settle`/`Approve`/`Reject`, `ProposalStatus`
- `internal/atomicfile/atomicfile.go` — 0600 temp+rename discipline
- `internal/hub/transcript.go` — `clip` bounds, transcript window (100/500) inspiring log clipping
- `internal/releases/walk_logging_test.go:186` — `sanitizeLog` precedent for secret-adjacent truncation
- `internal/api/server.go` + `proto/ghhud/v1/hub.proto` — HubService additive RPC pattern, `agentDenied` trust boundary note
- `specs/001-supervisor-case-actions/research.md` & `data-model.md` — prior decision log references
