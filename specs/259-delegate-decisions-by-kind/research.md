# Research: Delegate Decisions by Kind

**Branch**: `259-delegate-decisions-by-kind` | **Date**: 2026-12-29

This phase resolves every NEEDS CLARIFICATION / open design
question for this feature. No unknowns remain after this file.

---

## R-01: Delegable Kind Vocabulary

**Decision**: Delegable kinds are exactly `link_fix`, `wrap_up`,
`epic_plan`. They map to existing supervisor dispatch kinds:

- `link_fix` → `supKindCase` / `CaseSharedFailure` with
  `DecideLinkFix` (supervisor.go)
- `wrap_up` → `CaseActionWrapUp` (supervisor_action.go,
  release_wrapup.go) originated from `release_due` cases
- `epic_plan` → `supKindEpic` (epics.go) — an epic plan review

**Rationale**: Reuses the existing `supKindCase`, `supKindEpic`,
and `CaseActionKind` vocabularies. `link_fix` and `epic_plan`
already have dedicated supervisor kinds; `wrap_up` is the only
delegable action kind that is not a decision kind, so it is
named by its `CaseActionKind` rather than inventing a new
`supKind`. The spec's FR-003 allowlist is closed; any other
string fails load.

**Alternatives considered**:
- Minting new supKind values for delegation (rejected: would
  duplicate existing run dispatch and proposal routing).
- Allowing any `CaseActionKind` as delegable (rejected: violates
  FR-004 never-delegable list which is defined in epic terms,
  not action-kind terms; unbounded surface).

---

## R-02: Config Shape and Precedence with `mode`

**Decision**: New TOML key `delegate` under `[supervisor]`:

```toml
[supervisor]
mode = "propose"          # propose | act (existing)
delegate = ["link_fix", "wrap_up"]  # default []
# for epic_plan only:
epic_plan_repos = ["acme/app"]
objection_window = "4h"   # optional, default 4h
```

Rules:

- Absent / null / `[]` → no delegation.
- `mode` is retained for backward compatibility. When `delegate`
  is non-empty, `delegate` governs; `mode = "act"` is ignored
  for kind-granular decisions (spec Assumption). A deprecation
  warning is emitted when `mode = "act"` and `delegate` is set.
- `delegate` entries are validated at `Load` time; unknown or
  never-delegable values fail load with
  `supervisor delegate[2] = "release": never-delegable`.

**Rationale**: Additive change inside existing `[supervisor]`
table follows config.go's pattern (typed struct, hand-decoded
tables). Precedence rule matches spec's note that explicit
`delegate` is preferred when present.

**Alternatives considered**:
- Removing `mode` outright (rejected: breaks existing configs;
  constitution favors additive API/config evolution).
- Separate `[delegation]` table (rejected: scatters the owner's
  single "what may auto-apply" knob across two tables).

---

## R-03: Never-Delegable Enforcement Point

**Decision**: Enforce at config `Load` time (FR-022), not at
convene or apply time. The refused set is the epic's list:

- cutting or approving a release
- posting public comments or replies including `/ok-to-test`
- clearing a gate
- changing a quality threshold
- changing permissions
- touching credentials

Each is matched by substring-insensitive, case-insensitive check
against the `delegate` entry, with explicit blocklist strings and
a test per entry.

**Rationale**: Fail-fast per FR-022; misconfiguration visible
before any council runs. Load-time check follows existing
`normalizeSupervisorDefaults` / `checkSupervisorKinds` pattern.

**Alternatives considered**:
- Enforcing at apply time (rejected: violates FR-022 and lets
  bad config sit while councils are convened wastefully).

---

## R-04: Validate Edge Inputs

**Decision**:

- Each `delegate` element MUST be a non-empty string, unique
  within the array. Empty, duplicate, or non-string (integer,
  table) → `Load` error naming index and `want string`.
- Comparison is exact and case-sensitive for allowed values;
  case variants like `Link_Fix` are not delegable and fail with
  `want one of link_fix, wrap_up, epic_plan`.

**Rationale**: Matches AGENTS.md "validate before it reaches a
command" and spec FR-005. Strictness prevents silent fallback
(e.g., a trailing space becoming a no-op delegation).

---

## R-05: Immediate-Apply Paths (`link_fix`, `wrap_up`)

**Decision**: For these two kinds, when `delegate` includes the
kind, the proposal's council verdict is `agreed` for the
proposal's choice, the facts re-check passes, and both caps
allow it, the hub applies directly — no user approval, no window.

- `wrap_up` still runs `CaseAction.Validate`; 0 or 6+ PRs
  → error per FR-007 / issue #632, no apply.
- `link_fix` applies via existing `applyDecisions` path that
  sets `fix in #N` on grouped PRs.
- `wrap_up` applies via `release_wrapup.go`'s epic-open path
  (the wrap-up epic), not via a generic case-action execution.

**Alternatives considered**:
- Routing `wrap_up` through generic `ExecuteCaseAction`
  (rejected: release_wrapup has its own preconditions — tag
  validation, epic construction — already tested; reusing it
  preserves that safety net).

---

## R-06: Epic-Plan Objection Window

**Decision**:

- Opens only when `delegate` includes `epic_plan`, the plan has
  no gates (`internal/epic.Plan` gate scan), the repo is in
  `epic_plan_repos`, and council verdict is `agreed`.
- Stored as durable record in state dir: `delegation_windows.json`
  (id, epic ref, repo, plan hash, openedAt, countedDuration,
  deadline, state).
- `state`: `open` → `elapsed` → applied; `approved` → apply
  immediately; `objected` → closed without apply.
- Notification on open uses hub snapshot alert + configured
  notify path (existing owner-notification channel). A notify
  failure does not cancel the window — it is logged as a
  warning and the window counts anyway (answers edge case).
- Owner commands: `gh-hud supervisor pause` / `supervisor
  resume` and `gh-hud supervisor approve <window-id>` /
  `supervisor object <window-id>` (or TUI actions).

**Rationale**: Implements FR-010 through FR-013. Durability and
atomic writes follow FR-023. Command surface matches existing
`cmd/gh-hud` patterns.

---

## R-07: 08:00–20:00 Counting

**Decision**:

- Window duration default 4h counted = wall-clock hours where
  local hour ∈ [08:00, 20:00). Outside the interval time does
  not advance `countedElapsed`.
- Owner timezone from OS: `time.Local` as Go resolves it. If
  `Local.String()` is `UTC` and `/etc/localtime` absent, fall
  back to `UTC` and record the fallback in the window record;
  do not fail closed — counting still proceeds in UTC (answers
  timezone-undetermined edge case).
- DST handled by Go's `time.In(loc)` arithmetic; counted check
  uses `t.In(loc).Hour()` per tick, so a fall-back hour counts
  once per wall hour and a spring-forward skip does not count.
- Poll evaluated on hub refresh / state write, not via timer
  goroutine, to reuse existing polling budget.

**Rationale**: Spec assumption says local timezone as retrieved
from OS. Fallback to UTC preserves liveness while being auditable
in the window record. Using `time.Local` avoids new config.

**Alternatives considered**:
- New `timezone` config key (rejected: unnecessary; OS already
  provides it, and spec says OS).

---

## R-08: Facts Re-Check and Caps

**Decision**:

- **Re-check (FR-014)**: Immediately before any delegated apply,
  re-derive `CaseFacts` from live state (for `shared_failure`:
  `prs`, `on_base`, `base_oid`; for others: `stamp` and plan
  hash). Comparison is strict `equal` with `prs` sorted before
  compare (existing `CaseFacts.equal` + sort discipline). Any
  difference → no apply, case left for owner with reason
  `facts changed (prs base_oid stamp)`.

- **Daily cap (FR-015/017)**: Map `repo → {day, count}` in
  `delegation_counters.json`. `day` is the local calendar day
  key `YYYY-MM-DD` from `t.In(loc)` date components
  (`Format("2006-01-02")`), matching data-model.md
  `DailyCounter.day` and task T036 — not `Truncate(24h)`,
  which truncates absolute time and drifts across DST
  transitions. Rollover at boundary resets to 0. Fifth
  allowed, sixth refused per repo per day. Checked
  atomically under hub mutex with the apply; race on
  concurrent applies: the second of two that would exceed
  the cap sees the incremented count and is refused.

- **Per-case single-apply (FR-016/018)**: Map
  `caseID → lastAppliedFactsFingerprint` in `delegation_cases.json`.
  Fingerprint is `hash(prs|on_base|base_oid|stamp)`. If fingerprint
  equals stored → refuse; on facts change → allow one more.

- All three checks order: `paused? → re-check → daily cap →
  per-case cap → apply → persist counters/stamp`. Any refusal
  leaves case for owner.

**Rationale**: Directly implements FR-014 through FR-018.
Atomic mutex + durable file follows hub's existing `saveDecisionsLocked`
pattern and FR-023.

---

## R-09: Pause Semantics

**Decision**:

- `supervisor pause` writes durable `delegation_pause.json`
  `{paused: true, at: time}`; hub load reads it.
- While paused: every delegated kind behaves as non-delegated
  (FR-019); council `agreed` does not apply (FR-020 first half).
- Open objection windows: frozen, not cancelled. `countedElapsed`
  stops advancing; window resumes where it left off on `resume`.
- `resume` (`gh-hud supervisor resume` or config reload that
  clears pause) re-enables only the kinds currently in
  `delegate` (FR-021). Restart does not clear pause.

**Rationale**: Spec calls `pause` the emergency brake. Freezing
(rather than cancelling) preserves the owner's chance to approve
or object after the emergency; cancellation would silently drop a
pending decision.

---

## R-10: Storage and Proto

**Decision**:

- New files under state dir: `delegation_counters.json`,
  `delegation_cases.json`, `delegation_pause.json`,
  `delegation_windows.json`. Each written via `atomicfile.Write`,
  mode 0600, under hub mutex.
- No proto field meaning is changed (FR-024). If window/pause
  need client visibility, add new optional fields; older clients
  ignore them.

**Rationale**: Isolates delegation caps from `decisions.json`
and `cases.json` to avoid coupling. Atomic discipline is an
AGENTS.md rule.
