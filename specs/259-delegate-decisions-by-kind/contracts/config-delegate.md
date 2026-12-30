# Contract: [supervisor] delegate

**Branch**: `259-delegate-decisions-by-kind` | **Date**: 2026-12-29

This is the user-facing config contract for per-kind delegation.

## TOML

```toml
[supervisor]
# What Kinds May the Council Settle Without the Owner (FR-001)
# Default: [] — no delegation (FR-002). Absent, null, or [] means
# no council proposal is auto-applied.
delegate = ["link_fix", "wrap_up", "epic_plan"]

# Epic-Plan Allowlist (FR-009)
# Repos eligible for epic_plan delegation. Empty → none eligible.
epic_plan_repos = ["acme/app", "acme/other"]

# Objection Window Duration (FR-010)
# Counted time only inside 08:00–20:00 local (FR-010). Default "4h".
objection_window = "4h"
```

## Allowed values for `delegate` (FR-003)

Exactly: `link_fix`, `wrap_up`, `epic_plan`. Any other value
→ `Load` fails (checked after the never-delegable list
below, which fails first for forbidden values):

```
supervisor delegate[1] = "auto_merge": want one of link_fix,
wrap_up, epic_plan
```

## Never-delegable (FR-004, FR-022)

The following are never delegable and are refused at `Load`
before any council convenes, before the FR-003 allowlist
check runs. They are the epic #1029 list:

- cutting or approving a release
- posting public comments or replies including `/ok-to-test`
- clearing a gate
- changing a quality threshold
- changing permissions
- touching credentials

Example:

```
supervisor delegate[0] = "publish_release": never-delegable:
cutting a release may not be delegated
```

Matching is case-insensitive and substring-aware so that a kind
named `my_release_helper` still fails if it would permit one of
the above.

## Validation (FR-005)

- Each entry must be a non-empty string. Empty, duplicate, or
  non-string (integer, table, bool) → `Load` error naming the
  index and `want string`.
- Duplicate in different casings (`"link_fix"` and `"Link_Fix"`)
  is not a duplicate but the second fails as unknown value.

## CLI

```sh
gh-hud supervisor pause   # FR-019: stop all delegation at once
gh-hud supervisor resume  # FR-021: re-enable only listed kinds

# Objection window (FR-012)
gh-hud supervisor approve <window-id>
gh-hud supervisor object  <window-id>
gh-hud supervisor windows # list open windows
```

While paused, council `agreed` does not apply (FR-020) and open
windows do not advance. Pause is durable across restart.

## Behavior matrix

| delegate includes | council verdict | apply? |
|-------------------|-----------------|--------|
| —                 | any             | no (owner) |
| kind              | escalate / split| no (owner) |
| `link_fix`        | agreed          | yes, immediate, facts re-checked, caps enforced |
| `wrap_up`         | agreed          | yes, immediate, 1-5 bound, caps enforced |
| `epic_plan`       | agreed          | window (4h counted 08-20 local), approve/object/elapsed |

Caps (FR-014–018): facts re-check (fail closed), 5 per repo per
calendar day (local day), once per case until facts change.
