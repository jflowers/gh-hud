# Quickstart: Delegate Decisions by Kind

**Branch**: `259-delegate-decisions-by-kind` | **Date**: 2026-12-29

This guide validates the feature end-to-end. Each scenario maps
to an acceptance criterion in [spec.md](spec.md).

## Prerequisites

- Go 1.27, `gh` CLI logged in
- Hub built: `make build` → `./gh-hud`
- State dir isolated: `export GH_HUD_STATE=/tmp/gh-hud-test`
- No required extra config; `delegate` defaults to empty.

## Setup

```sh
make build
export GH_HUD_STATE=/tmp/gh-hud-test
rm -rf "$GH_HUD_STATE" && mkdir -p "$GH_HUD_STATE"
```

Create a minimal config at `~/.config/gh-hud/config.toml` (or the
path under test) with council reviewers configured for local
testing; the file below omits unrelated keys.

```toml
[supervisor]
mode = "propose"
delegate = ["link_fix", "wrap_up"]   # mutate per scenario

[supervisor.council]
timeout_secs = 30
min_reviewers = 2
[[supervisor.council.reviewers]]
model = "openai/gpt-4o"
lens = "evidence"
[[supervisor.council.reviewers]]
model = "anthropic/claude-sonnet"
lens = "process"
```

## Validation Scenarios

### 1. No delegate → no auto-apply

Config has no `delegate` entry. Start hub, create a
`shared_failure` case with a `link_fix` proposal, convene a
council that agrees. Expected: decision NOT auto-applied; case
waits for owner. (Spec US1 #1, FR-002)

```sh
# config without delegate key
./gh-hud serve &  # or hub test harness
# drive a case via dispatch test helper; assert Proposal stays
go test -race ./internal/dispatch -run TestDelegationEmptyMeansNone -count=1
```

### 2. Allowlisted kinds only

`delegate = ["link_fix", "wrap_up"]` allows those two, not
`epic_plan`. (Spec US1 #2-3)

```sh
go test -race ./internal/dispatch -run TestDelegationAllowlist
```

Expected: `isDelegable("link_fix") == true`,
`isDelegable("epic_plan") == false`.

### 3. Unknown / forbidden kind refuses load

`delegate = ["release"]` or any never-delegable entry.

```sh
go test -race ./internal/config -run TestDelegateRefusesForbidden
```

Expected: `Load` returns error naming the entry and position;
hub does not start with bad config.

### 4. Delegated link_fix applies on agreed

`shared_failure` case `acme/app#42` with `link_fix`, council
`agreed`.

```sh
go test -race ./internal/dispatch -run TestLinkFixDelegatedApplies
```

Expected: PRs show `fix in #42`; no owner input needed.

### 5. Delegated wrap_up applies; 1-5 bound enforced

`wrap_up` with `pr_numbers=[10,11]` tag `v0.9.0` applies; 0 or 6
via `Validate` fails.

```sh
go test -race ./internal/dispatch -run TestWrapUpBound
```

Expected: 0 or 6 → `Validate` error mentioning 1-5 bound per
#632, no apply.

### 6. Escalate / dissent does not apply

Same delegated kinds but council `escalate` or split choices.

```sh
go test -race ./internal/dispatch -run TestDelegatedEscalateStaysWithOwner
```

Expected: case waiting for owner.

### 7. Epic-plan objection window

`delegate` includes `epic_plan`, repo in `epic_plan_repos`,
plan has no gates, council `agreed` → window opens, notification
sent.

```sh
go test -race ./internal/dispatch -run TestEpicPlanWindowOpens
```

Approve early → applies immediately; object → closes without
apply; gated plan or unlisted repo → no window.

### 8. 08:00–20:00 counting

Default 4h counted. Window opened at 19:00 reaches counted 4h
only after spanning off-hours that did not count.

```sh
go test -race ./internal/dispatch -run TestWindowCountedHours
```

Uses injected clock; no sleep.

### 9. Facts re-check, daily cap, per-case cap

```sh
go test -race ./internal/dispatch -run TestFactsRecheck
go test -race ./internal/dispatch -run TestDailyCapFivePerRepo
go test -race ./internal/dispatch -run TestPerCaseOnceUntilFactsChange
```

Expected: stale facts → no apply; sixth per repo per day →
no apply; same facts second apply → refused; facts change →
allow one more.

### 10. Pause

```sh
go test -race ./internal/dispatch -run TestPauseStopsAll
```

`supervisor pause` stops all delegation; open windows freeze;
`resume` restores only listed kinds.

## Full Check

```sh
make ci
```

All tests must pass; no Gaze CRAP increase; no coverage floor
drop.
