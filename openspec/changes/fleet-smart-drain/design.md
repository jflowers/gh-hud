# Design

## D1: The machine renders; gh-hud doesn't model chezmoi

Listing "paths no worker gets" in Go would copy `.chezmoiignore`, a template
over role and hostname, and drift from it. Rendering both commits with the
machine's own data answers the same question exactly, in about a second. It
also catches a `run_onchange` script whose content changes through a hash of
another file.

`--plan` compares the applied commit with the target, not the target with
the disk, so local drift doesn't count. Today's pin-only rule ignores drift
too. What a render can't show (externals, `.chezmoiremove`, chezmoi's own
config) is listed by path, and drains.

## D2: Ask only when the paths don't already answer

A range of pins alone clears without a plan, so most rollouts add no ssh
round trip. A machine is asked only if its applied `fleet-apply` has
`--plan`: an older one would take the flag for a commit.

## D3: The Ansible planner is a script of its own

A `fleet-ansible` from before this change would treat an unknown flag as a
real run. The hub runs the target's copy, so there is no bootstrap gap.

It compares files a run reads, then each host's resolved inventory. Another
host's variable counts only if a playbook reads it through
`hostvars[x].name`; any other use of `hostvars` makes them all count.
`ansible-playbook --check` was rejected: tasks skipped in check mode would
hide changes.

## D4: Going ahead is bounded

- Only the first busy machine is drained while it waits. Draining all of
  them would empty the fleet.
- One machine must have the target first, which keeps the canary.
- The hub never goes ahead: its apply can restart gh-hud.
- The machine leaves placement before the check that counts, so an agent
  that starts in between sends it back in line.
- A probe is kept per target, so the 5-second drain tick makes no GitHub
  calls.

## Risks

- While a machine applies ahead, the waiting one isn't rechecked. It can sit
  idle for the length of that apply. One apply at a time is worth that.
- A new playbook run only by hand must be added to the planner's `BY_HAND`
  list. Forgetting costs a needless drain, not a missed one.
