# Proposal

## Why

The rollout of dotfiles 736c8e5..bf4e25a drained lap2 for 16 minutes, and
held idle mini2 behind it, for a range that changed only tool pins on both.
Three rules caused it:

- the drain check read the range's changed paths, so docs, hub-only files
  and another host's script counted against every machine;
- any path under `ansible/` ran fleet-ansible, and so drained, everywhere;
- a machine waiting for its agents held every machine after it.

Replaying the last 60 dotfiles commits on lap2, 43 drained it. In 25 of
those nothing but pins changed there.

## What Changes

- A machine is asked what a range changes on it (`fleet-apply --plan`, in
  dotfiles), and drains only for that.
- The hub asks the dotfiles repo's `ansible/fleet-ansible-plan` whether
  fleet-ansible has anything new to do for a machine, and skips it if not.
- Machines that can apply now go ahead of one that is waiting.

Not changing: what counts as safe under live agents (tool pins except
herdr, and gh-hud's config), one apply at a time, the failure pause, and
the API. `no_drain` and `drain_why` keep their meaning.

## Capabilities

### New Capabilities

- `specs/fleet-smart-drain/spec.md`: when a rollout drains a machine, and
  which machine goes next.

### Modified Capabilities

None.

## Impact

- **Code**: internal/fleet (plan.go, ahead.go, pinonly.go, ansible.go,
  fleet.go).
- **Dotfiles**: `fleet-apply --plan` and `ansible/fleet-ansible-plan`. Either
  repo can land first. Until a machine has applied a commit with `--plan`,
  it drains as it does today.
- **GitHub budget**: still one compare per probe. A range beyond pins now
  also reads one to three files per machine. A machine waiting behind a busy
  one can be probed twice per target.

## Constitution Alignment

- **Composability First**: PASS. What the dotfiles mean to a machine is
  answered in the dotfiles repo; gh-hud reads a verdict.
- **Testability**: PASS. Both plans go through Runner, and every scenario
  names its test.
- **Security by Default**: PASS. Every unknown drains. Commits are checked
  as 40 hex characters before they reach a command, and a plan prints names,
  never contents.
