# Design

## Context

`releases.Cut` dispatched the release workflow and matched the run by
head SHA and a 10-second window, so a `gh ship release` of the same
commit at the same moment could be taken for the cut's run. Nothing
on the hub approved deployment reviews.

## Goals

- Approve only the run gh-hud started for the owner, and only once
  per environment and attempt.
- Never approve or reject anything else; show it to the owner with
  why, wherever they look.

## Non-Goals

- Changing environment protection rules.
- A general deployment-review inbox for repos outside repos.yaml.

## Decisions

- **The nonce identifies; the actor proves.** The nonce isn't secret:
  anyone who can dispatch can type one. Rules 1 (recorded owner cut)
  and 2 (`actor` and `triggering_actor` are the token's login) are
  what make the run trusted; the nonce only tells it apart.
- **A cut whose run wasn't found in time** is matched later by the
  nonce in the run name, on the cut's commit and within minutes of
  it, and the run ID saved. Every other rule still applies.
- **"Once" is per environment and attempt.** A second gated job, or a
  re-run the owner starts, is approved only when rules 1 to 6 hold for
  it too; an environment gh-hud already approved on an attempt is
  never approved again.
- **Rule 5 counts skipped jobs as fine**: ship's callers skip jobs by
  design (snake-eyes' GitHub release job), but any other conclusion of
  a finished job refuses, and at least one job must have succeeded.
- **Its own file, not dispatch's state.json.** The cut records sit
  beside dispatch's files in the state dir with the same temp-file +
  rename write (#826 will single-source it); state.json is dispatch's
  run list and its loader rejects other shapes.
- **Only the hub that owns dispatch approves**, so two gh-huds sharing
  a state dir never review the same run.
- **The comment names the plan.** In repos of the orgs that must never
  see this tool's name (internal/nameguard), it says "approved
  automatically for the release <owner> cut: <tag> at <sha> (nonce …)"
  instead of naming gh-hud: the guard refuses the write otherwise.
- **The environments come from repos.yaml** (`environments: [...]`
  per repo), so the list lives with the rest of the repo's release
  facts and a repo without it fails closed.
