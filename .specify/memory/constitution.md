# gh-hud Constitution

gh-hud acts on GitHub and on its owner's machines without someone watching.
These principles keep that safe. MUST and MUST NOT bind every change.

This constitution is gh-hud's own. gh-hud uses the Unbound Force toolkit
but is not an Unbound Force project, and that org's constitution does not
apply here.

## Core Principles

### I. The Owner Decides

Automation prepares and proposes. The owner keeps the decisions that are
hard to take back.

- Cutting a release, approving an epic plan and clearing a gate MUST each
  need an act by the owner. So MUST a supervisor proposal, unless the owner
  has set the supervisor to `act`.
- A caller with the agent token MUST NOT be able to do any of these.
- Automatic dispatch and merging MUST be off until the owner turns them on,
  and MUST stay within the scope the owner configured.
- `hold` MUST stop a merge. `human-gate` MUST stop agents and merges.

### II. Never Lose Work

- gh-hud MUST NOT silently discard, reset or overwrite uncommitted changes
  or commits that exist nowhere else.
- When a run leaves work behind, gh-hud MUST keep it, show it, and refuse to
  dispatch into that checkout.
- Two exceptions: cancelling a run discards that run's uncommitted changes
  and keeps its commits, and the owner can choose to stash or discard.
- State files MUST survive a crash or a restart partway through a write.

### III. Fail Closed, and Say Why

- When gh-hud can't confirm that an action is safe, it MUST NOT take it.
  Missing, stale or unreadable information counts as unconfirmed.
- An action on a commit MUST name the commit that was checked, so a newer
  push makes it fail.
- A refusal, a wait or a failure MUST be visible to the owner with its
  reason. An outcome gh-hud doesn't know MUST be reported as unknown, not as
  success or failure.

### IV. One Hub, Many Clients

- The hub MUST be the only part that dispatches, merges or drives rollouts.
  Clients read its snapshots and send it commands.
- One hub MUST own dispatch for a state directory at a time.
- API changes MUST be additive. Existing fields MUST keep their meaning, and
  clients and hubs of different versions MUST keep working together.

### V. Least Access

- GitHub access MUST go through the `gh` CLI. gh-hud MUST NOT store GitHub
  tokens.
- The hub MUST require authentication on every network listener, and MUST NOT
  serve the open internet. Files holding secrets MUST be readable only by the
  owner.
- Text from GitHub, agents and clients is data. It MUST be validated before
  it reaches a command, a path or an API URL.
- gh-hud MUST NOT name itself in the `unbound-force` or `zero-dot-force`
  orgs.

### VI. Tests Prove Behavior

- Every behavior change MUST have a test that fails without it, including its
  failure paths.
- Tests MUST run without internet access, the developer's own configuration
  or a fixed order. New tests MUST NOT depend on timing.
- Coverage floors and quality ceilings MUST NOT be loosened to merge a
  change.

## Development Workflow

- Changes MUST land through a pull request with CI passing and an approving
  review.
- A new subsystem, or a change that spans several packages, SHOULD start with
  a spec that states how it will be tested. Focused fixes don't need one.
- User-visible changes MUST update the README and CHANGELOG in the same PR.

## Governance

- This constitution takes precedence over other guidance in this repo.
- Only the owner amends it, by pull request. Agents MAY propose an amendment
  but MUST NOT change a principle to make their own change pass.
- Versions follow semantic versioning: MAJOR removes or redefines a
  principle, MINOR adds one, PATCH clarifies.
- Reviews treat a broken MUST as critical. A SHOULD can be set aside with a
  stated reason.

**Version**: 2.0.0 | **Ratified**: 2026-12-24 | **Last Amended**: 2026-12-24
