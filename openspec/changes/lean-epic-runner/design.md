# Design

## Context

- `startEpicPiece` (`internal/dispatch/epic_run.go`) finds the piece's
  approved epic and node, then:
  - `d.pieceRunner(repo) == config.RunnerFullsend` →
    `startFullsendPiece`, which posts `/fs-code` with
    `fullsendContext(e, n)` (epic, phase, retry hint, rules).
  - otherwise the opencode `issue` task. When its command is
    `uf.run-pipeline-plan` (`pipelinePlanCmd`) it goes through
    `dispatchWith`, whose `prep` writes `piecePlan(e, node,
    d.resumeNote(...))` into the checkout per candidate placement;
    else a plain `d.Dispatch(ctx, TaskIssue, it, true)`.
- `EpicsConfig.Runner` is a by-org map; `PieceRunner` returns
  `RunnerFullsend` or `RunnerAgent`. `checkRunners` warns at load about
  any other value, which then behaves as `"agent"`.
- A lean task is `issue@<name>`. `leanFor` checks `[agents.<name>]`
  exists, takes the task (`tasks`, default `["issue"]`) and covers the
  repo. `dispatchCore` refuses a machine the agent's `machines` don't
  name and one where `lean.Ready` fails (claude missing or logged
  out), then calls `dispatchLean`, which builds the prompt with
  `lean.Prompt(base, it, d.resumeNote(...))`. The note is appended
  after `prompts/issue.md`; the prompt has no plan-file slot and tells
  the agent not to write spec or plan files.
- `leanRecord` stores `Task: TaskBase(task)` (`issue`) and
  `Agent: "claude"`, `Harness: "lean"`. `pieceRuns` and
  `lastPieceRecord` match `Ref` and `Task == TaskIssue`, so lean runs
  already count toward a piece's runs, `max_runs`, `max_active`, the
  run budget and the supervisor's review, with no change.
- `epicRows` gives each piece a `PlanRow{Task: TaskIssue, Epic: …}`.
  The auto pass calls `startEpicPiece` for a row with `Epic` set and
  `StageNext`; a failed start pauses through `autoFailed` and
  `epicFailNote`, and `pieceFailed` shows the pause on the row.
- `TestAutoPlan_NeverLean` asserts no `Plan` row's `Task` or
  `Stage.Task` names an agent. The epic piece path keeps the row's
  task `issue` and picks the harness inside `startEpicPiece`.
- `pieceBrief` (`epic_report.go`) tells the supervisor the run was "the
  issue task, with a one-item plan file", or fullsend's code agent.
- After a piece's PR is open, the node is `in progress` and the PR
  gets rows from `pipelineTasks`: uf review, feedback, ci, rebase and
  auto-merge, by `[dispatch.*]`, whoever wrote the PR.

## Goals

- Let the owner run an org's epic pieces with the lean agent, opt in.
- Give a lean piece what an opencode piece gets from its plan file.
- Keep every existing limit, pause and review of a piece working.
- Keep the auto pass from choosing a lean task on its own.
- Compare lean and opencode pieces from the Records already kept.

## Non-Goals

- Lean runs for the supervisor's piece review, cases, proposals or the
  epic planner.
- Lean follow-through on the piece's PR (review, feedback, ci, rebase
  stay on opencode in the auto pass).
- A runner per epic or per piece.
- New Record or proto fields.

## Decisions

### D1: `[epics] runner` may name an agent

```toml
[epics]
runner = { "jflowers" = "claude", "fullsend-ai" = "fullsend" }
```

A value other than `"agent"` and `"fullsend"` names an
`[agents.<name>]` entry. `PieceRunner` returns it as is; a new
`config.RunnerIsAgent(value)` (or the dispatcher's own check) tells
the agent name from the two fixed runners. `checkRunners` takes the
configured agents and warns, at load, about a value that is neither a
fixed runner nor a configured agent, and about an agent that doesn't
take `issue`. The warnings stay warnings, as today: a bad runner value
must not stop the hub loading.

The default is unchanged: an org the map doesn't name runs `"agent"`,
the opencode `issue` task. Nothing changes until a config names an
agent.

Alternatives considered:

- A new `[epics] lean = ["org"]` list. Rejected: `runner` already says
  "who works an approved epic's pieces", by org, and a third value
  keeps one place to look.
- A per-epic label (`epic-runner:claude`). Deferred (open question 1):
  the comparison wants whole orgs first, and a label is text anyone
  with triage can set.

### D2: The piece's context rides the prompt's note

A lean piece gets no plan file. `piecePlan` is the Plan File Contract
of `/uf.run-pipeline-plan` (a numbered line with a change name), and
the issue prompt tells the agent not to write spec or plan files. The
context goes into the note `lean.Prompt` already appends:

1. A new `pieceContext(e, n)` holds the text both runners share: the
   piece is part of epic E (title, phase); do only this issue; don't
   edit the epic's body to record progress (#118); on a `retry`
   verdict, the supervisor's why and hint; the epic's rules.
   `fullsendContext` and `piecePlan` are rebuilt on it, so all three
   runners carry the same rules and the same retry hint. Each keeps
   its own framing (fullsend's footer and size cap; the plan file's
   one-line form).
2. The lean note is `pieceContext(e, n)` followed by
   `d.resumeNote(m, co.Dir, ref)`, so a retry placed where an earlier
   run left work is told so, as the plan file says it today.
3. `prompts/issue.md` is unchanged. A piece's note is plain prose
   after it; the prompt's own "Done means" and `run-result:` lines
   still govern the run.

The note names no tool (`nameguard.Check` in a test, as the lean
prompts are checked) and stays under a size cap like fullsend's, so a
long rule list can't crowd out the prompt.

Alternative considered: write the plan file anyway and name its path
in the note. Rejected: the file's format is uf's, the lean prompt
forbids plan files, and a file left in the checkout would be picked up
by `git add -A` in a careless run.

### D3: Starting a lean piece

`startEpicPiece` gains a third branch, before the opencode one:

```go
switch r := d.pieceRunner(repo); {
case r == config.RunnerFullsend:
	return d.startFullsendPiece(ctx, *e, node, row.Item)
case d.isAgentRunner(r):
	return d.startLeanPiece(ctx, *e, node, row, Task("issue@"+r))
}
```

`startLeanPiece`:

- Refuses up front with `leanFor`'s reason when the agent isn't
  configured, doesn't take `issue` or doesn't cover the repo.
- Keeps the unread-labels refusal (`labelsUnknownWhy`) the opencode
  branch has: placement still goes by labels.
- Calls `dispatchWith(ctx, lean, it, true, …)`; `dispatchCore` already
  refuses machines outside `[agents.<name>] machines` and machines
  where claude is missing or logged out. The note (D2) is built per
  placement, because the resume note depends on the checkout; the
  `prep` hook, or a field the hook sets on the dispatch, carries it to
  `leanArgs` in place of the bare resume note.

No fallback to opencode. A piece whose agent can't take it, or that no
machine can run, fails to start: `autoFailed` pauses it,
`epicFailNote` says why once, and `pieceFailed` shows the row as
waiting or needing you. Falling back would spend the piece's runs on a
runner the owner didn't pick and mix the comparison.

### D4: Runs, retries and the budget

No change to counting. A lean run's Record has `Task = issue`, so:

- `pieceRuns` counts it toward `max_runs` ("epic: N runs, still no
  PR" at `StageNeedsYou`), `max_active` and the epic's run budget.
- `lastPieceRecord` finds it, so the supervisor reviews a lean run that
  left no PR, and its `retry` hint reaches the next run through D2.
- `epicRetryAfter` spaces retries as for opencode runs.
- A piece that ran under one runner and then another (the owner
  changed `runner` between runs) has one count over both.

A test pins each: a piece with two lean runs and no PR shows
`StageNeedsYou` "epic: 2 runs, still no PR" at `max_runs = 2`; a lean
run counts toward the budget; a live lean run makes the piece
`running` and holds a `max_active` slot.

### D5: The supervisor's piece brief names the harness

`pieceBrief` gets a third framing for `rec.Harness == "lean"`: the
hub ran a headless agent with the issue prompt and the epic's context
in its note; the run ended without a PR that closes the issue. It
lists `Result` (`failed`, `nothing`) and the run's `why` beside the
existing status, failure, branch, pushed commits, leftovers and last
message. The verdicts (`retry`, `human`, `drop`, `follow_up`) are
unchanged. The supervisor's own run stays on opencode (`askAgent`).

### D6: The auto pass and lean tasks

`lean-pr-tasks-FR-008` says auto-dispatch never starts a lean
`feedback`, `ci` or `rebase` run, and `TestAutoPlan_NeverLean` checks
that no `Plan` row names an agent. This change keeps both and states
the line plainly:

- **The auto pass never chooses a lean task for an item.** No
  `pipelineTasks` result, `PlanRow.Task` or `Stage.Task` names an
  agent; epic piece rows stay `TaskIssue`. `TestAutoPlan_NeverLean` is
  unchanged and still passes.
- **An approved epic's piece starts on the runner its org names.**
  That is the owner's choice twice over: the `[epics] runner` value
  they wrote, and the epic plan they approved, which is what lets any
  piece start. `startEpicPiece` is the only caller that turns a row
  into `issue@<name>`.

A new test, `TestAutoPlan_LeanOnlyForEpicPieces`, pins the edge: with
`runner = { "acme" = "claude" }` and `[dispatch.issue]` auto on, a
plain issue in `acme` starts the opencode `issue` task, and an
approved epic's piece in `acme` starts `issue@claude`. A piece in an
org the map doesn't name starts opencode.

The lean Record of an epic piece has `Auto = true`, as an opencode
piece's has; `Agent` and `Harness` say it was lean.

### D7: The PR's follow-through is unchanged

Once a lean piece's PR closes the issue, the node is `in progress` and
the PR is an ordinary PR to the auto pass: uf review (the council),
`feedback`, `ci`, `rebase` and auto-merge run by `[dispatch.*]` on
opencode, exactly as for an opencode-written PR. The lean prompt's
"Closes #N" line is what ties the PR to the piece. This change adds
no code for it; a test asserts that a lean piece's PR gets the same
auto rows as an opencode piece's.

### D8: Measurement

Records already carry `Harness`, `Agent`, `Model`, `Result`, `PR`,
`Usage` and start/finish times (#995). A piece's runs join to their
epic by `Ref` through the epic's plan. Comparing an org's lean pieces
with another's opencode pieces needs `gh-hud runs -json` and the
epic's plan, no new field. The README's epics section says how.

## Risks / Trade-offs

- **The note grows the prompt.** A long rule list could crowd the
  issue prompt; D2 caps the note as fullsend's context is capped.
- **Two counters for one piece.** A runner change between runs counts
  both kinds against `max_runs`. That's intended: the limit is on the
  piece, not the harness.
- **Lean runs only on the hub by default.** `[agents.claude] machines`
  defaults to the hub; with `max_concurrent = 0` a lean piece waits.
  The failure note names the agent's machines so the wait isn't
  silent.
- **The supervisor reads less.** A lean run leaves a stream-json log,
  not an opencode session; the brief has the last message and result
  line, which is what it reads for opencode runs too.

## Open Questions

1. Should a single epic be able to pick its runner (a label or a plan
   field), overriding the org's? Deferred until the org-level
   comparison says whether it's wanted.
2. Should the lean issue prompt get a piece-specific variant
   (`prompts/piece.md`) instead of a note, if runs show the agent
   gives the note less weight than the prompt body?
3. Should a lean piece fall back to opencode when no machine can run
   claude (logged out everywhere), instead of waiting? D3 says no; the
   owner may prefer progress to a clean comparison.
4. Should Records gain an `Epic` field so a report needs no join
   through the plan? Not needed for the comparison; cheap if wanted.

## Migration Plan

1. Ship: no config names an agent, nothing changes.
2. A dotfiles PR sets `runner = { "jflowers" = "claude" }` under
   `[epics]`.
3. Run a few epics; compare pieces by `Harness` with the opencode
   pieces from earlier epics.
4. Rollback: remove the value. Pieces already running finish; the next
   start is opencode.
