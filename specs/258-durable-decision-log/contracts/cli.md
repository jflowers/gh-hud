# Contract: CLI — gh-hud decisions

**Command**: `gh-hud decisions [flags]` (also `gh-hud decision log` alias not required).

## Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--repo` | string | "" | Filter `owner/name` |
| `--case-id` | string | "" | Exact `case_id` (`kind|repo|check`) |
| `--since` | duration or RFC3339 | 180d ago | Inclusive lower bound on `decided_at` (`7d`, `2026-01-01`) |
| `--until` | duration or RFC3339 | now | Inclusive upper bound |
| `--settled-by` | string | "" | `owner`/`council`/`rule` |
| `--outcome` | string | "" | `unknown`/`check_passed` |
| `--limit` | int | 100 | 1..1000 |
| `--offset` | int | 0 | pagination |
| `--json` | bool | false | JSON output (entries array) |
| `--plain` | bool | false | Suppress colors (test-friendly) |

## Output (non-JSON)

One line per entry, newest first:

```
<decided_at> <case_id> <settled_by>/<settlement> <applied or "no decision"> [outcome]
repo=acme/app check=ci prs=40,41 on_base=false
  brief: <clipped>
  proposal: <summary> options=[...] actions=...
  outcome: <unknown|check_passed observed_at>
```

Empty result: `no decisions matched` on stderr, exit 0, no entries.

## Hub follower behavior

When this hub follows another owner, `gh-hud decisions` reads from the follower's own `StateDir/decisions-log.jsonl` (local hub state). Remote hub's log not merged.

## Verification

- `make build && gh-hud decisions --repo acme/app --since 7d` returns only matching entries (US3 AC1-2).
- `gh-hud decisions --case-id shared_failure|acme/app|ci` exact match.
- Table-driven tests in `cmd/gh-hud/decisions_test.go` (not yet created; tasks will cover).

## Related spec requirements
FR-011, FR-009, FR-015.
