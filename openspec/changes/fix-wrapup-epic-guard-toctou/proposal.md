# Proposal

## Why

`WrapUpRelease` at `internal/dispatch/release_wrapup.go:99`
checks for an open wrap-up epic under `d.mu`, then
releases the lock before minutes-scale GitHub I/O
(reading wrap-up issues, posting the release piece
and epic, wiring sub-issues). A retry after a failed
epic-open passes the guard again and can double-open,
and overlapping owner calls both pass while the Mac
button stays enabled during the 2-minute RPC (issue
#630, review r4995220302 on PR #577). The
one-release-at-a-time-per-repo invariant from #548
needs a guard that survives the I/O window.

## What Changes

- Keep the in-flight wrap-up marker a concurrency
  guard: set under `d.mu` before GitHub I/O, cleared
  on every return. Concurrency is refused with
  `is being opened`; retry safety is not the marker's
  job.
- Make retry safety come from required, stateless
  detection: before posting either deterministic-title
  issue (the release piece `Cut release <tag> of
  <repo>` or the epic `Release <repo> <tag>`), look up
  an existing open issue with that title and reuse it
  instead of posting a duplicate. A failed lookup
  fails closed. Detection reconciles in-process
  retries and post-restart retries alike.
- Validate wrap-up inputs before they reach a GitHub
  path, title, or body: repo as `owner/name` with a
  bounded charset, tag as a `v`-prefixed semantic
  version; failures return `ErrWrapUp` with no GitHub
  request.
- Surface the in-flight wrap-up state to clients so
  the Mac app can disable the Wrap Up button while the
  RPC is in progress, matching the hub-side refusal
  with a client-side affordance.
- Add the missing hub-layer per-repo guard
  (`Hub.wrappingUp` under `h.wrapMu`, mirroring
  `Hub.CutRelease`'s `h.cutting` under `h.cutMu`), so
  overlapping hub RPCs for the same repo never both
  reach the dispatcher.

## Capabilities

### New Capabilities

- `wrapup-epic`: how a wrap-up epic is opened for a
  due release — one open epic per repo, an in-flight
  guard across GitHub I/O, retry safety through
  stateless detection, hub-side mutual exclusion,
  client-visible in-flight state, owner-only opening,
  and validated inputs.

### Modified Capabilities

None — `openspec/specs/` has no prior capability to
modify; this change establishes the first.

### Removed Capabilities

None.

## Impact

- **Code**: `internal/dispatch/release_wrapup.go`
  (detection + validation), `internal/dispatch/
  dispatch.go` (`wrappingUp` lifetime comment), a repo
  format check alongside `CheckCaseID`, `internal/hub/
  release.go` (hub guard), `internal/api/convert.go` +
  `proto/` (the additive `wrapping_up_repos` field),
  `macos/` Wrap Up affordance.
- **Docs**: `CHANGELOG.md` Unreleased entry for the
  guard fix (issue #630); `README.md` MUST be updated
  in the same PR to describe the Wrap Up affordance
  disabling while a wrap-up opens — the affordance
  change is guaranteed user-facing, not conditional.
- **Tests**: `internal/dispatch/
  release_wrapup_test.go` (concurrency, retry-reuse,
  fail-closed, validation), `internal/hub/` (hub
  guard), `internal/api/` round-trip for the new
  field.
- **Ops**: no new config or migration; two bounded
  extra reads per wrap-up attempt (detection), an
  owner-initiated action.
- **Compatibility**: API additive only — the new
  `wrapping_up_repos` field carries in-flight state;
  older clients ignore it and older hubs never send
  it.

## Constitution Alignment

Assessed against gh-hud's own constitution
(`.specify/memory/constitution.md`, principles I–VI).

### I. The Owner Decides

**Assessment**: PASS

Opening a wrap-up epic stays an owner-only action
(`CallerOwner` via the hub, `owns` in the dispatcher);
the agent token is refused. Nothing merges, cuts, or
clears a gate on its own; the plan still waits for the
owner's approval.

### II. Never Lose Work

**Assessment**: PASS

No state files are reset or discarded. The orphan
piece a partial failure leaves is named in the
returned error (its ref), so created work is visible,
never silently lost; detection reuses it on retry.
Rollback is reverting the PR.

### III. Fail Closed, and Say Why

**Assessment**: PASS

Every refusal carries a named error: `already has an
open wrap-up epic`, `is being opened`, invalid repo or
tag, wrap-list problems through `ErrWrapUp`. A failed
detection lookup fails closed rather than posting over
an unknown state; a timeout error reports what the
attempt completed.

### IV. One Hub, Many Clients

**Assessment**: PASS

Client visibility flows through the hub snapshot and
an additive proto field — clients read snapshots and
send commands; no client talks to GitHub directly.
Older clients and hubs keep working in either
direction (`TestUIStaysAClient` still holds).

### V. Least Access

**Assessment**: PASS

Repo, tag, and case id are validated before they reach
a GitHub API path, title, or body — no unvalidated
value can escape the intended endpoint. The posted
bodies still never name this tool (nameguard
unchanged), and only the owner's token can open
issues.

### VI. Tests Prove Behavior

**Assessment**: PASS

Every requirement carries a channel-synchronized test
that fails when its guard is deleted, asserting exact
refs, errors, and the mutation log — no sleeps, polls,
or deadline races, per the repo's test rules.
