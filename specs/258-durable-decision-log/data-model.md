# Data Model: Durable Decision Log (258)

**Branch**: `258-durable-decision-log` | Spec: [spec.md](./spec.md) (FR-001..015) | Plan: [plan.md](./plan.md)

## Entities

### 1. DecisionLogEntry

Immutable record of one settled case — the durability slice for #1032.

| Field | Type | Required | Notes |
|-------|------|----------|-------|
| `id` | `string` | yes | ULID/uuid v4, unique per entry; `proposalID` hash is not stable across restarts, so new id on settlement |
| `case_id` | `string` | yes | Exactly `Case.ID` — `kind|repo|check` (e.g. `shared_failure|acme/app|ci`). Stable identity for reopen case creates new Entry |
| `kind` | `CaseKind` string | yes | Currently `shared_failure`; open set per spec |
| `repo` | `string` | yes | `owner/name` copy for filter without parsing case_id |
| `check` | `string` | yes | Check name copy |
| `facts` | `CaseFacts` | yes | As observed at decision time: `prs []int`, `on_base bool`, `base_oid string`, `stamp string` (where applicable) |
| `brief` | `string` | no | Supervisor brief snapshot; clipped, sanitized/redacted |
| `proposal` | `ProposalSnapshot` | yes | As emitted |
| `opinions` | `[]Opinion` | no | Council opinions with `model` + `text` when present |
| `settled_by` | `enum owner|council|rule` | yes | Who settled (Assumption: council path not blocked) |
| `settlement` | `enum approved|rejected|different_choice|applied` | yes | Owner verdict or applied |
| `applied` | `*Decision` | no | Nil when nothing applied; when set, carries kind/summary/options/actions/fix_pr |
| `run_ids` | `[]string` | no | Run IDs only (Op spec assumption: no copy of Epic/Pipeline/Prompt/PieceVerdict) — links to Snapshot.runs |
| `outcome` | `string` | yes | `unknown` initially/absent; `check_passed` when observed; open set for future observed reasons |
| `decided_at` | `time.Time` (RFC3339Nano, UTC) | yes | Settlement moment; retention authority; monotonic clock guard: if `time.Now()` < last entry's decided_at (clock backward), use `last.decided_at + 1ns` so ordering never inverts |
| `observed_at` | `*time.Time` | no | When outcome became visible |

Validation:
- `case_id` non-empty, ≤512 chars, no control chars/newlines (mirrors `ExecuteCaseAction` bounds in proto)
- `decided_at` not zero; `observed_at` nil when outcome unknown
- `run_ids` elements validated as ID-like (non-empty, no spaces) but not existence-checked at write time (retention of runs independent)

### 2. ProposalSnapshot

| Field | Type | Notes |
|-------|------|-------|
| `id` | string | Proposal.id when present |
| `summary` | string | Under 300 chars clipped, sanitized |
| `options` | []string | ≤5, sanitized |
| `actions` | []CaseAction | When present — direct copy via same wire tags |
| `kind` | DecisionKind | escalate/link_fix/answer/command as emitted |
| `by` | string | Supervisor agent name |

### 3. Opinion

| Field | Type | Notes |
|-------|------|-------|
| `model` | string | Model identifier (e.g. provider/model) |
| `text` | string | Clipped to `maxOpinionText` (8000 runes), sanitized |
| `created_at` | time.Time | When opinion emitted |

### 4. RunLink (by convention)
No struct — `run_ids []string` only. Consumers join against `Snapshot.runs` by id; missing run (retention) is still a valid link (edge case: `run_id` no longer in Snapshot.runs — entry remains, client shows "run expired").

### 5. Filter (query object)

| Field | Type | Notes |
|-------|------|-------|
| `repo` | string | owner/name filter |
| `case_id` | string | Exact Case.id filter |
| `since` | *time.Time | Inclusive, on decided_at |
| `until` | *time.Time | Inclusive, on decided_at |
| `settled_by` | string | owner|council|rule |
| `outcome` | string | unknown|check_passed |
| `limit` | int | 1..1000, default 100 |
| `offset` | int | pagination |

Rules: `since`/`until` default to 180-day window (`now-180d` .. `now`). Empty Filter returns newest-first within window. `case_id` + `repo` conjunctive (disagree → empty).

## State Transitions

```
[case live] --settled--> Append Entry(decided_at=now, outcome=unknown, settled_by, settlement, applied, brief/proposal)
      |
      via hub refresh observing base check pass
      v
Entry(outcome=check_passed, observed_at=now) — rewritten via atomicfile.Write, not appended (new line would duplicate id)
```

Reopen with same `case_id` creates **new** Entry with new `id` and `decided_at`; original Entry keeps its outcome.

## Storage Mapping

- On-disk: `decisions-log.jsonl`, one JSON object per line (`json.Marshal(Entry)` + "\n"), mode 0600.
- In-memory: `[]Entry` newest-first post-filter; for 10k entries <40MB.
- Retention: read filters out `decided_at < now-180d`; compaction rewrites file without those lines.

## Cross-References
- `Case` / `CaseFacts` / `Decision` / `CaseAction` — `internal/dispatch/supervisor.go` & `supervisor_action.go` (source of truth, not duplicated)
- `Proposal` — `internal/dispatch/supervisor_run.go` (`ProposalStatus`, `Proposal`)
- `Run` — `Snapshot.runs` (`internal/model` / proto `Run`), linked by id only per FR-006
