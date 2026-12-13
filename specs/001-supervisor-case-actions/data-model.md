# Data Model: Supervisor Case Actions

**Branch**: `001-supervisor-case-actions`
| **Date**: 2026-12-12
| **Spec**: [spec.md](spec.md) | **Plan**: [plan.md](plan.md)

## Entities

### Case

Existing entity (no schema change). Escalated
cases carry a `Decision` with optional actions.

| Field | Type | Notes |
|-------|------|-------|
| `id` | `string` | Stable key: `kind\|repo\|check` (e.g. `shared_failure\|jflowers/gh-hud\|ci`) |
| `kind` | `CaseKind` (`shared_failure`, `fullsend_pr`, `review_reply`) | Unchanged. This feature only augments `escalate` decisions. |
| `repo` | `string` | `owner/name` |
| `check` | `string` | Check name or case label |
| `pr` | `int` | Set for `review_reply` / `fullsend_pr` cases |
| `facts` | `CaseFacts` (`prs[]`, `on_base`, `base_oid`, `stamp`) | Lapse key; decision lapses when facts change. |
| `decision` | `*Decision` | Nil when undecided. |
| `supervising` | `bool` | Agent run in flight. |
| `proposal` | `*Proposal` | Pending proposal awaiting owner. |

**Relationships**: `Case 1 ── 0..1 Decision`;
`Decision 1 ── 0..many CaseAction`.

**Validation**: Unchanged (`caseID` format,
`checkDecision`).

### Decision

Augmented. The new `actions` collection is optional
and backward-compatible.

| Field | Type | Notes |
|-------|------|-------|
| `case` | `string` | Case ID this decision answers. |
| `kind` | `DecisionKind` | `link_fix`, `escalate`, `answer`, `command` — existing values unchanged. Actions only appear on `escalate`. |
| `fix_pr` | `int` | For `link_fix`; unused here. |
| `summary` | `string` | Human-readable, ≤300 chars. Preserved per FR-004. |
| `options` | `[]string` | Free-text suggestions, ≤5 entries. Preserved. |
| `actions` | `[]CaseAction` | **New**: 0..n structured actions. Empty or absent means backward-compat rendering (FR-003). |
| `by` | `string` | Author (`hud-supervisor` or `hud-supervisor, approved`). |
| `facts` | `CaseFacts` | Snapshot of case facts at decision time. |
| `decided` | `time.Time` | When accepted. |
| `replies` / `command` | `[]Reply` / `string` | For `answer` / `command` kinds — unchanged. |

**Proto shape**:

```proto
message Decision {
  string case_id = 1;
  string kind = 2;
  int64 fix_pr = 3;
  string summary = 4;
  repeated string options = 5;
  string by = 6;
  CaseFacts facts = 7;
  google.protobuf.Timestamp decided = 8;
  repeated ReviewReply replies = 9;
  string command = 10;
  repeated CaseAction actions = 11; // NEW
}
```

**Validation**:

- If `kind != "escalate"` then `actions` MUST be
  empty (FR-008 + allowlist guard).
- `len(actions)` MUST be ≤9 (a hard ceiling — the
  TUI keybind cap). A longer list fails `checkDecision`
  and takes the single supervisor retry path (FR-005);
  a retried decision that still exceeds the ceiling is
  refused. Surfaces render at most the first
  nine actions.
- `len(options) <= 5`, `len(summary) <= 300`
  (existing `checkDecision` limits) still apply.
- Each `CaseAction` in `actions` MUST individually
  pass `Validate()` (see below).
- `actions` and `options` correspond loosely but
  are not required to be 1:1. Every action SHOULD
  have a matching human-readable option string so
  older clients can convey it, but the mapping is
  advisory (FR-004).
- `CaseFacts.equal` still governs lapse: a
  superseded `Decision` is not executable even if its
  `actions` remain well-formed.

**State transitions**: Identical to existing
`Decision` lifecycle (`supervise` → `decisions.json`
→ `applyDecisions` → `writeCases` → `Snapshot.cases`).
New field does not add a transition.

### CaseAction

New entity. One concrete, owner-executable step.

| Field | Type | Required | Notes |
|-------|------|----------|-------|
| `kind` | `CaseActionKind` (enum) | Yes | Closed set: `rerun_workflow`, `rerun_check`, `reinspect`, `post_comment`, `noop_push`, `dispatch`. Open for future extension (FR-001). |
| `label` | `string` | Yes | Human-readable button text (e.g. `"Re-run ci (linux)"`, `"Post /ok-to-test"`). Non-empty, ≤60 chars. |
| `repo` | `string` | Per-kind | `owner/name` where applicable. MUST match `^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`, ≤100 chars, and MUST be a repository involved in the case's live facts (out-of-scope repos fail validation, FR-005). |
| `pr_numbers` | `[]int64` | Per-kind | Involved PRs to surface on the card (FR-016). Used by `post_comment`, `noop_push`, `dispatch`. ≤5 entries, each >0. Type matches the proto `repeated int64` (no lossy conversion in T008). |
| `run_id` | `int64` | Per-kind | GitHub Actions run ID for `rerun_workflow`. MUST be >0. |
| `job_name` | `string` | Per-kind | Check / job name for `rerun_check`. ≤255 chars, no control characters. |
| `comment` | `string` | Per-kind | Comment body for `post_comment`; non-empty, ≤65536 chars, no control characters. A first-line slash-command MUST be on the configured per-repo safe-command allowlist (default `/ok-to-test`, `/retest`, `/fs-review`, `/fs-fix`) — any other leading command fails validation (FR-002, FR-005). Rendered as plain text by surfaces. |
| `branch` | `string` | Per-kind | Target branch for `noop_push`; REQUIRED when the action's `pr_numbers` holds more than one entry, and inferred from the sole PR's head branch only when exactly one PR is involved. MUST name a PR head branch recorded in the case's live `CaseFacts` for `repo` — arbitrary refs are invalid. ≤255 chars, no control characters. |
| `check` | `string` | Per-kind | Associated check name for display. ≤255 chars, no control characters. |

**Proto shape**:

```proto
enum CaseActionKind {
  CASE_ACTION_KIND_UNSPECIFIED = 0;
  CASE_ACTION_KIND_RERUN_WORKFLOW = 1;
  CASE_ACTION_KIND_RERUN_CHECK = 2;
  CASE_ACTION_KIND_REINSPECT = 3;
  CASE_ACTION_KIND_POST_COMMENT = 4;
  CASE_ACTION_KIND_NOOP_PUSH = 5;
  CASE_ACTION_KIND_DISPATCH = 6;
}

message CaseAction {
  CaseActionKind kind = 1;
  string label = 2;
  string repo = 3;
  repeated int64 pr_numbers = 4;
  int64 run_id = 5;
  string job_name = 6;
  string comment = 7;
  string branch = 8;
  string check = 9;
}
```

**Per-kind required params**:

| Kind | Required fields |
|------|-----------------|
| `rerun_workflow` | `repo`, `run_id` |
| `rerun_check` | `repo`, `job_name` |
| `reinspect` | `repo`, `pr_numbers[0]` |
| `post_comment` | `repo`, `comment`, `pr_numbers[0]` |
| `noop_push` | `repo`, `branch` (REQUIRED when >1 `pr_numbers` entry; inferred from the single PR otherwise) |
| `dispatch` | `repo`, `pr_numbers[0]` |

**Display fields (FR-016)**: for `rerun_workflow` and
`rerun_check`, `pr_numbers` SHOULD be populated when the
triggering case involves PRs so surfaces can render
scope before tapping; the field is not required for
execution.

**ExecutionTier** (derived, not serialized):

```go
func (a CaseAction) Tier() ExecutionTier {
  switch a.Kind {
  case CaseActionRerunWorkflow, CaseActionRerunCheck,
       CaseActionReinspect, CaseActionPostComment:
    return TierImmediate
  case CaseActionNoopPush, CaseActionDispatch:
    return TierUndoable
  }
  return TierImmediate
}
```

**Validation rules** (normative, checked by
`Validate()` before any backend dispatch):

- `kind` MUST be in the closed enum; unknown values
  MUST fail `Validate()` (allowlist, FR-008).
- `label` MUST be non-empty and ≤60 chars.
- `repo` MUST match `^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`,
  be ≤100 chars (GitHub owner/repo charset), and name a
  repository involved in the case's live facts;
  out-of-scope repositories fail validation.
- `run_id` MUST be >0. Each `pr_numbers` entry MUST
  be >0 and the list MUST hold ≤5 entries.
- `job_name`, `branch`, and `check`, when present,
  MUST be non-empty, ≤255 chars, and contain no
  control characters.
- For `noop_push`, `branch` MUST name a PR head
  branch present in the case's live `CaseFacts` for
  `repo`. `branch` is REQUIRED when the action's
  `pr_numbers` holds more than one entry — a missing
  `branch` fails validation (FR-005 retry); only when
  exactly one PR is involved may it be absent, in
  which case the Hub infers that sole PR's head
  branch. Arbitrary or untracked refs MUST fail
  validation before any push.
- `comment` MUST be non-empty, ≤65536 chars, and
  contain no control characters. When the first
  line is a slash-command, that command MUST be on
  the configured per-repo safe-command allowlist
  (default `/ok-to-test`, `/retest`, `/fs-review`,
  `/fs-fix`) — any other leading command fails
  validation (prompt-injection guard, FR-002).
  Surfaces MUST render comments as plain text
  (no markdown auto-execution).
- `label`, `job_name`, `branch`, and `check` MUST
  NOT contain shell metacharacters (`;`, `&`, `|`,
  backtick, `$`, `(`, `)`, `<`, `>`, `"`, `'`, `\`);
  `comment` posts only through the typed GitHub
  API. Per FR-002 no parameter is ever interpolated
  into a shell command.
- All per-kind required fields MUST be present per
  the table above.
- Validation runs before any backend dispatch; a
  `Decision` containing any invalid `CaseAction`
  fails `checkDecision` and the supervisor retry
  path is invoked once (FR-005).

**Relationships**: Nested inside `Decision`;
not a standalone top-level entity.

### ExecutionResult

Outcome of executing one `CaseAction`.

| Field | Type | Notes |
|-------|------|-------|
| `status` | `string` | `ok`, `pending_undo`, `superseded`, `error`; `cancelled` is returned only by `CancelPendingAction` |
| `result` | `string` | Human-readable message (FR-017 error text or success detail). |
| `action_index` | `int` | Echoed for client correlation. |
| `case_id` | `string` | Echoed. |

Proto as `ExecuteCaseActionResponse`:

```proto
message ExecuteCaseActionResponse {
  string result = 1;
  string status = 2; // ok | pending_undo | superseded | error
}
```

The `superseded` status is produced by liveness re-validation
in both tiers, not the undo tier only: at undo-tier timer fire
(FR-010) and, symmetrically, at immediate-tier commit time —
the Hub re-reads the live decision and re-validates via
`CaseFacts.equal` immediately before committing each
immediate-tier side effect (FR-015; research Decision 5,
tasks T060/T015).

### PendingAction (internal, not persisted across restart)

Transient undo-window state for `TierUndoable`
actions.

| Field | Type | Notes |
|-------|------|-------|
| `case_id` | `string` | |
| `action_index` | `int` | |
| `action` | `CaseAction` | Copied from decision at creation time. |
| `expires_at` | `time.Time` | `created + 5s` |
| `timer` | `*time.Timer` | Fires `_commit` unless `Cancel()` stops it. |

**State transitions**:

```
pending_undo ──(cancel within ~5s)──▶ cancelled
pending_undo ──(timer fires)──▶ re-validate liveness
  ├─ still live → executing ──▶ ok | error
  └─ superseded → suppressed (status "superseded")
```

**Timer-fire re-validation (FR-010)**: at expiry the
Hub MUST re-read the live decision under lock and
re-validate that it is still live (`CaseFacts.equal`)
and, for `noop_push`, that the target branch is still
the live PR head; failed re-validation suppresses the
side effect and records `status: "superseded"` with
a human-readable result. Validation, the transition
to `executing`, and the deferred side effect are one
critical section under the per-case pending lock
(actions are rare and serialized per case; the
FR-019 flight guard prevents re-entry).

Persistence: in-memory map keyed by
`case_id:action_index` on the Hub; lost on crash
is acceptable (owner can retry; the action was
never committed).

### AuditEntry

Durable record of every execution and cancellation
attempt — accepted or rejected (FR-018/FR-019).

| Field | Type | Notes |
|-------|------|-------|
| `ts` | RFC 3339 time | Attempt time. |
| `caller` | `string` | Authenticated caller identity per the Hub trust boundary. |
| `case_id` | `string` | Case the attempt targeted. |
| `action_index` | `int` | Echoed index. |
| `kind` | `string` | Action kind; `cancel` for CancelPendingAction attempts. |
| `target` | `string` | Sanitized target — `repo/run_id`, `repo#pr`, `repo:branch`. |
| `outcome` | `string` | `executed`, `rejected`, `cancelled`, `error`. |
| `detail` | `string` | Short sanitized reason (per FR-017); ≤4 KiB, truncated with an ellipsis marker beyond that. |

Persistence: append-only JSON lines at
`StateDir/actions-audit.jsonl`, one line per
attempt, never rewritten in place. Storage is
bounded: the file is capped at 1 MiB and rolls
over atomically (write `actions-audit.jsonl.tmp`,
fsync, rename over the rolled generation — never
truncate in place), dropping the oldest lines once
either the size cap or the ≥90-day retention
floor is exceeded, whichever binds first. Rejected
attempts (invalid auth, unknown case_id, invalid
index) are coalesced per caller — at most one entry
per minute with a bounded counter — so floods
cannot drive disk writes. `case_id` is
attacker-controlled, so the coalescing key MUST NOT
include it: keying per caller+case_id mints a fresh
bucket per request and bypasses the limit, while
the per-caller bound caps the total
rejected-attempt write rate regardless of how many
distinct case_id values are cycled (paired with the
FR-006 case_id input bounds). Accepted executions
and cancellations are always logged, unthrottled.
Analysis (the SC-008 adoption proxy, security
forensics) reads the file directly — no query API
is in scope for this feature.

## Invariants

- A `CaseAction` is never auto-executed (FR-009).
- `actions` is absent/empty on non-`escalate`
  decisions (enforced by `checkDecision`).
- `Decision` with any `actions` MUST also carry its
  `options` prose so older clients remain coherent
  (FR-004, SHOULD).
- Structural ops (`merge`, `close`, `branchProtection`)
  MUST NOT appear as `CaseAction` kinds.
- `CaseFacts` equality still determines whether a
  decision (and its actions) is live.
- Both tiers re-validate liveness before side
  effects: the undo tier at timer fire (FR-010) and
  the immediate tier immediately before commit
  (FR-015) — liveness re-checks are not
  undo-tier-only.

## Storage

Go JSON on disk (`decisions.json`):
`Decision` marshals `actions` with `omitempty`.
Existing files without the field unmarshal to an
empty slice — no migration needed. `PendingAction`
is not serialized.

Proto clients regenerate via `make proto`.
