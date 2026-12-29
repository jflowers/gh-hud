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
one-item plan file for `/uf.run-pipeline-plan`. The piece's PR then
gets uf review, feedback, ci and rebase from the auto pass, all on
opencode. The README says "Epics and auto-dispatch stay on opencode",
and `TestAutoPlan_NeverLean` pins that the auto pass never plans a
lean task.

The epic is where the time goes: a piece waits for its run before the
next one starts, so a 4-hour uf run holds the epic's slot for 4 hours.
The owner wants to mix runners per step, e.g. implement with the lean
agent, review with uf's council, fix CI with the lean agent, and to
set a preferred mix by org now. Later, telemetry may let the
supervisor choose the mix per piece from its context, so every run
must record what it ran under.

This revision follows the review of #1001: one runner per org becomes
a configured pipeline of runners per step; a runner that can't run
errors with an alert; the piece prompt choice is recorded and
followed up in #1010; and Records gain an `Epic` field.

## What Changes

- `[pipelines.<name>]` names a runner per step: `issue`, `review`,
  `feedback`, `ci`, `rebase`. A runner is `"agent"` (the opencode task
  `[dispatch.<task>]` configures, uf's commands), `"fullsend"` (the
  `issue` step only), or an `[agents.<name>]` entry (the lean agent).
  A step left out is `"agent"`; `review` is always `"agent"`.
- `[epics] pipeline = { org = "<name>" }` picks the preferred pipeline
  for an org's approved epics. `[epics] runner` keeps working as a
  shorthand for a pipeline whose `issue` step is that runner. An org
  named in neither runs all steps on `"agent"`, as today.
- The pipeline governs an approved epic's pieces (the `issue` step)
  and each piece's PR (the PR steps), and only those. Whether a step
  runs at all is still `[dispatch.<task>]`'s; the pipeline says who
  runs it.
- A lean piece gets the epic's context in a note after the issue
  prompt (the epic and phase, do only this issue, the epic-body rule,
  the epic's rules, the retry hint, the resume note), and no plan
  file. Whether a prompt of its own works better is #1010.
- A step whose runner can't run (not configured, doesn't take the
  task or cover the repo, no machine for it, claude missing or logged
  out) doesn't fall back. The start errors, the hub raises a new
  `runner unavailable` alert, and the row needs you with the reason.
  Full slots are not this: the row waits, as now.
- Lean piece runs count as the piece's runs: `max_runs`, `max_active`,
  the run budget, and the supervisor's review, whose brief names the
  harness. The supervisor's own agents stayed on opencode while this
  change was in scope; `add-claude-code-as-a-supervisor-backend` has
  since picked that up.
- The auto pass still never chooses a lean task by itself: plan rows
  keep the base task, and only a pipeline the owner configured turns a
  piece's step into a lean run.
- Records gain `Epic`, `Pipeline`, `Prompt` and the supervisor's
  `PieceVerdict`/`PieceVerdictWhy`, so a later supervisor (and #1010)
  can learn which mix works in which context.

Out of scope: the supervisor choosing a pipeline (this change leaves
the seam and the data); pipelines for items outside an approved epic;
lean `review`; lean runs for the supervisor's own agents.

## Capabilities

### New Capabilities

- `lean-epic-runner`: configured pipelines of runners for an approved
  epic's pieces and their PRs, the lean piece's context, the
  unavailable-runner alert, and the Record fields that say what ran.

### Modified Capabilities

- `[epics] runner` becomes a shorthand for a pipeline (design D2).
- `lean-pr-tasks-FR-008` (auto-dispatch never starts a lean
  `feedback`, `ci` or `rebase` run) gains one exception: the PR of an
  approved epic's piece whose pipeline names a lean agent for that
  step (design D7).
- `run-record-harness` gains the Record fields in design D9.
- The supervisor's piece review brief names the harness of the run it
  judges, and its verdict is copied onto that run's Record.
