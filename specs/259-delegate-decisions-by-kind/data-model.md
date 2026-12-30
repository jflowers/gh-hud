# Data Model: Delegate Decisions by Kind

**Branch**: `259-delegate-decisions-by-kind` | **Date**: 2026-12-29

## Entities

### 1. DelegationConfig

Owner's allowlist for council settlement.

| Field | Type | Constraints |
|-------|------|-------------|
| `delegate` | `[]string` | Each entry exactly `link_fix`, `wrap_up`, or `epic_plan`. Non-empty string, unique, fail closed at `Load` if not. Default `[]`. FR-001..005 |
| `epic_plan_repos` | `[]string` | Each `owner/name` matching actionRepo. Empty means no repo eligible for `epic_plan`. FR-009 |
| `objection_window` | `time.Duration` | Default 4h counted. String like `"4h"` in TOML. Must be >0. FR-010 |

**Relationships**: Lives inside `config.SupervisorConfig`. Effective
when `delegate` non-empty; otherwise delegation disabled.

**Validation** (at `config.Load`):

- Must be `[]string`; any non-string entry → error naming index.
- Empty or duplicate → error naming entry.
- Value not in `{link_fix, wrap_up, epic_plan}` → error naming
  value and position (FR-003).
- Any entry matching never-delegable blocklist → error (FR-004/022).
  Blocklist entries (case-insensitive): `release`, `publish`,
  `comment`, `ok-to-test`, `gate`, `threshold`, `permission`,
  `credential` — plus exact forbiddens per epic #1029.
- `mode = "act"` with non-empty `delegate` → warning; `delegate`
  governs.

### 2. CouncilDecision (existing, referenced)

Verdict the council convened over a supervisor proposal.

| Field | Type | Notes |
|-------|------|-------|
| `proposalFacts` | `CaseFacts` | As seen at proposal time |
| `verdict` | `CouncilVerdictKind` | `agreed` or `escalate` |
| `choice` | `string` | Chosen option on `agreed` |

Delegation applies only when `verdict == agreed` (FR-006).

### 3. WrapUpAction (existing, constrained)

Executable step for `wrap_up`.

| Field | Type | Constraints |
|-------|------|-------------|
| `repo` | `string` | `owner/name`, ≤100 |
| `pr_numbers` | `[]int64` | 1 to 5 inclusive per #632; `Validate` enforces (FR-007) |
| `tag` | `string` | `vX.Y.Z` (`releaseTag`) |

**Validation**: `CaseAction.Validate` returns bound error for 0 or
6+ entries; proposal must not apply in that case.

### 4. ObjectionWindow

Time-bounded hold for `epic_plan`.

| Field | Type | Notes |
|-------|------|-------|
| `id` | `string` | `epicPlan|<repo>|<planHash>` |
| `epicRef` | `string` | Epic identifier |
| `repo` | `string` | Must be in `epic_plan_repos` |
| `planHash` | `string` | Hash of plan content to detect facts change |
| `openedAt` | `time.Time` | Wall-clock open |
| `countedDuration` | `time.Duration` | Default 4h counted |
| `state` | `WindowState` | `open` `elapsed` `approved` `objected` |
| `tzFallbackUTC` | `bool` | True when owner TZ undetermined, fell back to UTC |
| `bankedCount` | `time.Duration` | Counted time banked at the pause (FR-020): the count while frozen, the head start after resume. Omitted while never frozen |
| `countFrom` | `time.Time` | Anchor the count resumes from after a freeze lifted (the lift instant). Omitted until a resume |
| `frozenAt` | `time.Time` | The freeze instant; set exactly while frozen — `state` stays `open`. Omitted while not frozen |
| `decision` | `string` | `approve` or `object` + actor + timestamp |

**State transitions**:

```
open ──approve──► approved ──► applied
open ──object──►  objected ──► closed (not applied)
open ──elapsed(4h counted, no objection)──► elapsed ──► applied
paused: open ──► frozen (count stops; state stays open) ──resume──► open
```

**Counting rule**: Only hours 08:00–20:00 local advance
`countedElapsed`. Off-hours do not count. Derived from
`time.Now().In(loc).Hour()` per evaluation tick.

**Guards**: Opens only when delegate includes `epic_plan`,
repo in allowlist, plan has no gates, council `agreed`.
Otherwise no window (FR-008/009).

### 5. ApplyGuard

Pre-apply checks plus caps.

| Field | Type | Notes |
|-------|------|-------|
| `liveFacts` | `CaseFacts` | Re-derived from current state |
| `proposalFacts` | `CaseFacts` | Facts at council time |
| `dailyCount` | `map[repo]DailyCounter` | repo → count today; resets at local day boundary (FR-017) |
| `lastApplied` | `map[caseID]FactsFingerprint` | Case → last applied facts hash (FR-018) |
| `paused` | `bool` | Global pause flag durable (FR-019/020) |

**DailyCounter**:

| Field | Type | Notes |
|-------|------|-------|
| `day` | `string` | `YYYY-MM-DD` in local TZ |
| `count` | `int` | 0..5 per repo per day |

**Fingerprint**: `hash(sorted(prs) | on_base | base_oid | stamp)`.
Strict equality; `prs` sorted before hash to make ordering
irrelevant (spec edge case: prs ordering rule).

**Evaluation order** (atomic under hub mutex):

1. `paused?` → refuse, leave for owner
2. Facts re-check (`liveFacts.equal(proposalFacts)`) → if differ,
   refuse (FR-014)
3. Daily cap (`count < 5` for repo's day) → if 5 already, refuse
   (FR-015)
4. Per-case cap (`fingerprint != lastApplied[caseID]`) → if equal,
   refuse (FR-016)
5. Apply → increment daily, store fingerprint, persist atomically

Race: two applies at same second for same repo — second sees
incremented count from first (mutex), respects cap.

### 6. NeverDelegableKind

Kind the system must never auto-apply. Not stored; it is the
config-load blocklist that makes a delegate listing fail before any
council runs (FR-022/004).

Members: cutting/approving a release, posting public comments or
replies including `/ok-to-test`, clearing a gate, changing a
quality threshold, changing permissions, touching credentials.

### Storage Layout (FR-023)

All under hub state directory (`d.o().StateDir`):

- `delegation_counters.json` — `map[repo]DailyCounter`
- `delegation_cases.json` — `map[caseID]Fingerprint`
- `delegation_pause.json` — `{paused, at}`
- `delegation_windows.json` — `[]ObjectionWindow`

Each rewritten via `atomicfile.Write(path, data)` (temp file
then rename, mode 0600) under `d.mu` when hub owns dispatch.

### Proto / Hub API (FR-024)

No existing field meaning is changed. If delegation state must be
visible to TUI/apps, new optional fields are added (e.g.,
`delegationPause`, `objectionWindows`). Older clients ignore
unknown fields.
