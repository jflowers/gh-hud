# Proposal

## Why

Issue #829: snake-eyes publishes to PyPI from a job in the protected
`release` environment (required reviewer: the owner, self-review
allowed), so every release waits on a manual review on GitHub. When
the owner cuts a release through gh-hud they have already decided:
`CutRelease` takes only the owner and asks before it dispatches. A
second approval of the same decision is friction, not a check. The
gate still matters for every release gh-hud didn't start, so it stays
on the environment, and gh-hud approves only what it can prove it
started for the owner. The v0.2.1 release (run 51654104401) was the
first cut from the Mac app and still needed the review by hand.

## What Changes

- **Cuts send a nonce.** When the release workflow declares a `nonce`
  workflow_dispatch input, `releases.Cut` sends a random one with the
  tag, and finds its run by the nonce in `display_title`, not by
  commit and a 10-second window alone.
- **The hub records the owner's cuts** (`release-cuts.json` in the
  state dir, temp-file + rename, dropped after 7 days), so approval
  survives a restart.
- **The release gate** (`releases.Gate`) approves a waiting
  deployment through `POST …/pending_deployments` only when all seven
  of the issue's rules hold, with a comment naming the plan. It never
  rejects on its own.
- **Everything else waits on the owner, with why.** The Releases
  watcher lists every run waiting on a review in a `repos.yaml` repo
  (`ReleaseRepo.waiting`), an alert fires when one starts waiting, and
  the owner approves or rejects it from the CLI (`gh-hud release
  approve|reject`), the Mac app (menu and Releases pane), never MCP
  (it lists them in `hud_attention`, with no tool to act).
- **repos.yaml names the environments** gh-hud may approve, per repo
  (`environments: [release]`); a repo that names none is never
  approved automatically.

## Out of Scope

- Changing who may approve on GitHub's side.
- Approving on npmjs.com (staged npm versions need 2FA).
- The callers' side: adding the `nonce` input and `run-name` to
  zero-dot-force/snake-eyes' release.yml, `environments` to ship's
  repos.yaml, and documenting the convention in ship's README.
