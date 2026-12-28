# Quickstart: Durable Decision Log (258)

## Verify design (no code yet)

```bash
# 1. Spec + plan readable
cat specs/258-durable-decision-log/spec.md | head -n 40
cat specs/258-durable-decision-log/plan.md
cat specs/258-durable-decision-log/research.md
cat specs/258-durable-decision-log/data-model.md
ls specs/258-durable-decision-log/contracts/

# 2. Proto additive check (should pass before any proto edit)
make proto-breaking   # expect PASS (no change yet)

# 3. Build + tests still green
make ci   # tidy, proto-check, lint, test -race -shuffle, vuln
```

## Verify implementation (once built)

```bash
make build   # go build -o gh-hud ./cmd/gh-hud

# Empty log -> empty list, no error (US3 AC4)
./gh-hud decisions --json   # expect {"entries":[]}
# Same via hub RPC (requires hub running)
# Via MCP: hud_decisions tool returns entries:[] with no error

# Seed data: approve a supervisor proposal for shared_failure|acme/app|ci, prs=[40,41]
# After case closes (PRs no longer share failure) — live cases.json no longer shows it
cat ~/.local/share/gh-hud/cases.json | jq .
# But history retains it:
./gh-hud decisions --repo acme/app --json | jq '.entries[0].case_id'
# => "shared_failure|acme/app|ci" and facts.prs == [40,41] (US1 AC1)
# After base_oid moves: same history retains original base_oid abc (US1 AC2)

# Owner verdict (US2)
./gh-hud decisions --json | jq '.entries[] | [.settled_by, .settlement]'
# approve -> ["owner","approved"], reject -> ["owner","rejected"], different choice -> ["owner","different_choice"]

# Filters (US3)
./gh-hud decisions --repo acme/app          # only acme/app
./gh-hud decisions --since 7d               # within 7 days
./gh-hud decisions --case-id "shared_failure|acme/app|ci" | head

# Outcome (US4): merge fix_pr=42 and let lint pass on main, wait one refresh
./gh-hud decisions --case-id "shared_failure|acme/app|ci" --json | jq '.entries[0].outcome'
# => "check_passed" with observed_at set; reopening creates new entry (US4 AC2)

# Retention & redaction (US5)
# Insert entry with decided_at = now-181d -> not returned; now-180d -> returned (boundary inclusive)
# Brief containing ghp_ + 36 'a's must store redacted form, never raw (SC-005)

# Corruption resilience: truncate last JSONL line mid-object, run `gh-hud decisions` still lists prior entries with warning
```

## Edge cases to check manually

- Same case reopens → new entry, old outcome preserved
- Clock backward between two writes → second entry's decided_at = first + 1ns
- repo + case_id disagree → empty set
- Follower hub reads via API still succeeds (ListDecisions via follower path)
- Run ID no longer in Snapshot.runs → entry still returned, client shows expired

## Proto generation (when implementing hub-api.md)

```bash
make proto
make proto-breaking  # must still pass (additive only)
make mac-check && make android  # clients still compatible
```
