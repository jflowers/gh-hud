# Proposal

## Why

The lean agent (`issue@claude`) beat uf's `issue` task in a 10-pair
comparison in jflowers/gh-hud on 2026-12-26: 10 of 10 PRs merged in
about 52 minutes and $8 in all, against uf's 8 of 10 in about 17.5
hours. Since `lean-pr-tasks` (#986, implemented in #995) every Record
also says which harness ran it, the model, the result and the usage.

An approved epic's pieces can't use it. `startEpicPiece` has two
runners: fullsend (`[epics] runner = { org = "fullsend" }`) and
everything else, which dispatches the opencode `issue` task with a
one-item plan file for `/uf.run-pipeline-plan`. The README says "Epics
and auto-dispatch stay on opencode", and `TestAutoPlan_NeverLean`
pins that the auto pass never plans a lean task.

The epic is where the time goes: a piece waits for its run before the
next one starts, so a 4-hour uf run holds the epic's slot for 4 hours.
The owner wants a piece's implementation from the lean agent, then the
PR followed through as now: uf review, feedback, ci, rebase and
auto-merge, all from the normal auto pass.

## What Changes

- `[epics] runner` takes a third kind of value: the name of an
  `[agents.<name>]` entry, e.g. `runner = { "jflowers" = "claude" }`.
  An approved epic's pieces in that org start as `issue@claude`.
  Orgs not named keep `"agent"` (opencode); nothing changes unless a
  config names an agent.
- A lean piece gets the epic's context in its prompt: the epic and
  phase, "do only this issue", the rule about the epic's body, the
  epic's rules, the supervisor's retry hint and the resume note. It
  gets no plan file: the plan file is uf's contract.
- Placement is the lean agent's: `[agents.<name>] machines`, the
  claude-installed-and-logged-in check, label rules. A piece the
  agent can't take (the agent doesn't take `issue`, doesn't cover the
  repo, or no machine can run it) doesn't fall back to opencode: it
  stops with the reason.
- Lean piece runs count as the piece's runs, as they already would:
  `max_runs`, `max_active`, the run budget, "N runs, still no PR", and
  the supervisor's review of a run that left no PR, whose brief says
  which harness ran.
- The auto pass still never picks a lean task by itself. The one lean
  start in it is an approved epic's piece in an org whose runner names
  the agent. Plan rows keep the base task `issue`.
- Once the piece's PR is open, nothing new happens: the normal auto
  pass runs uf review, feedback, ci and rebase on it, as on any PR.

Out of scope: lean runs for the supervisor's own agents (piece review,
cases, proposals, the epic planner); lean `review`; a lean runner
chosen per epic or per piece; new Record fields.

## Capabilities

### New Capabilities

- `lean-epic-runner`: choosing, prompting, placing, counting and
  reviewing lean runs of an approved epic's pieces.

### Modified Capabilities

- `[epics] runner` (config) accepts an agent name besides `"agent"`
  and `"fullsend"`.
- The supervisor's piece review brief names the harness of the run it
  judges.
- `lean-pr-tasks-FR-008`'s rule that auto-dispatch never starts a lean
  task gains one stated exception: an approved epic's piece whose
  org's runner names the agent (design D6).
