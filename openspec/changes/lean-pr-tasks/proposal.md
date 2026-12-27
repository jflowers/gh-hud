# Proposal

## Why

The lean agent (`issue@claude`) replaced uf's `issue` task well in a
10-pair comparison in jflowers/gh-hud on 2026-12-26:

- Lean: 10 of 10 PRs merged, 9 on their first review, about 52 minutes
  and $8 in all (3 to 9 minutes a run).
- uf: 8 of 10 merged, about 17.5 hours in all (47 minutes to 4 hours a
  run), and 4 runs ended with their outcome unknown.

The lean agent still takes only the `issue` task. A PR it opens goes
back to opencode for every later step: `/uf.address-feedback` on
review comments, `/uf.fix-ci` on a red check, `/uf.rebase-pr` on a
conflict. The agent menus show no lean choice on a PR at all, which is
what a person sees when they open one.

The data to compare the two harnesses is also missing. A lean run's
cost, turns and model stay in its log on the worker; `Record.Usage` is
nil for lean runs; and nothing on a Record says "lean" or "uf" except
an empty `Agent`. A lean feedback run that skipped the toolkit's
feedback-triage artifact would also drop every finding on its PR out
of the field-outcomes rates as untriaged.

## What Changes

- The lean agent can take the PR tasks `feedback`, `ci` and `rebase`,
  started by hand like `issue@claude`. `review` stays on opencode.
- `[agents.<name>]` gains `tasks`, the tasks the agent may take. It
  defaults to `["issue"]`, so today's configs behave as now.
- A prompt per task in `internal/lean/prompts/`, in the style of
  `issue.md`.
- The run result gains a `nothing` status (the task needed no change)
  and, for `feedback`, a per-thread list of decisions.
- Judging a PR task checks that the PR the agent names is the item's
  own PR, that it pushed commits unless the status is `nothing`, and
  that the push kept the pre-run head's work (`--force-with-lease`
  semantics).
- A lean `feedback` run leaves a schema-valid feedback-triage 1.1.0
  artifact in the checkout, written by the hub from the run's result.
- Every Record, uf or lean, says which harness ran it, which model,
  how the run ended (`done`, `nothing` or `failed`), the PR and its
  head after the run; a lean run's `Usage` is filled from the CLI's
  result event.

Out of scope: lean `review` (it posts as the review bot, whose token
the lean launcher removes on purpose); auto-dispatching any lean PR
task; the telemetry exporter for Records (telemetry plan step 5).

## Capabilities

### New Capabilities

- `lean-pr-tasks`: offering, placing, prompting, judging and recording
  lean runs of the PR tasks `feedback`, `ci` and `rebase`.
- `run-record-harness`: the harness, model, result, PR and head
  fields every run Record carries, and lean run usage.

### Modified Capabilities

- The lean agent's config (`[agents.<name>]`) gains `tasks`. The
  `issue-batch` task planned in `council-issue-batches` becomes one of
  its values (see design D1).
