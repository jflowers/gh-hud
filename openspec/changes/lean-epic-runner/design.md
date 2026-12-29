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
- fullsend already mixes runners per step: `fullsendOwnsPR` hands a
  fullsend-written PR's `feedback`, `ci` and `rebase` to fullsend's
  fix agent (`postFix`) while gh-hud's uf review still runs.
- A lean task is `<task>@<name>`. `leanFor` checks `[agents.<name>]`
  exists, takes the task (`tasks`, default `["issue"]`; `review` is
  refused) and covers the repo. `dispatchCore` refuses a machine the
  agent's `machines` don't name and one where `lean.Ready` fails
  (claude missing or logged out), then calls `dispatchLean`, which
  builds the prompt with `lean.Prompt(base, it, d.resumeNote(...))`.
  The note is appended after the task's prompt.
- `leanRecord` stores `Task: TaskBase(task)` and `Agent`,
  `Harness: "lean"`. `pieceRuns` and `lastPieceRecord` match `Ref` and
  `Task == TaskIssue`, so lean runs already count toward a piece's
  runs, `max_runs`, `max_active`, the run budget and the supervisor's
  review.
- An epic node has `PR`, the open PR working on it, which the epic
  status check fills.
- The auto pass (`dispatch.go`, the row loop) starts a row with `Epic`
  set through `startEpicPiece`; a fullsend PR's PR steps through
  `postFix`; everything else through `Dispatch(ctx, st.Task, …)`. A
  failed start pauses through `autoFailed`; `epicFailNote` and
  `autoFailNote` put a note in the snapshot, not an alert.
- The hub's alerts (`internal/hub/alerts.go`) have a type each,
  `ALERT_TYPE_*` in `hub.proto` up to `RELEASE_WAITING = 10`.
- `TestAutoPlan_NeverLean` asserts no `Plan` row's `Task` or
  `Stage.Task` names an agent.
- `epic.Epic.Reports` keeps only the latest report per piece: an older
  run's supervisor verdict is overwritten.

## Goals

- Mix runners per step for an approved epic's pieces and their PRs,
  with a preferred mix configured by org.
- Leave one place where a later supervisor can choose the mix, and
  record enough on every run to learn from.
- Give a lean piece what an opencode piece gets from its plan file.
- Keep every existing limit, pause and review of a piece working.
- Fail loudly, never silently switch runners.

## Non-Goals

- The supervisor choosing a pipeline per piece (needs the telemetry
  this change starts recording).
- Pipelines for issues and PRs outside an approved epic. The config
  shape doesn't preclude it; `[dispatch]` could name a pipeline later.
- Lean `review`; lean runs for the supervisor's own agents.

## Decisions

### D1: Pipelines name a runner per step

```toml
[pipelines.lean-build]
issue    = "claude"   # implement with the lean agent
ci       = "claude"
rebase   = "claude"
feedback = "agent"    # uf's /uf.address-feedback
# review is always "agent": uf's council

[epics]
pipeline = { "jflowers" = "lean-build" }
```

The steps are the dispatch tasks `issue`, `review`, `feedback`, `ci`
and `rebase`. A runner is:

- `"agent"`: the opencode task `[dispatch.<task>]` configures. In this
  setup that is uf's commands. The default for every step.
- `"fullsend"`: only for `issue`. A pipeline whose `issue` is fullsend
  leaves the PR to fullsend as today (`fullsendOwnsPR`); PR steps it
  names are ignored, with a load warning.
- an `[agents.<name>]` name: the lean agent, as `<task>@<name>`. The
  agent must take that task (`tasks`).

`review` must be `"agent"`; the lean agent never reviews
(`lean-pr-tasks` D1). A pipeline is data, not code: `config.Pipeline`
is a map from step to runner with `Runner(step) string` returning
`"agent"` for a missing step.

Config loading warns, without failing, about an unknown step, an
unknown runner, `review` not `"agent"`, `"fullsend"` on a PR step, an
agent that doesn't take its step, and an `[epics] pipeline` value
naming no pipeline. A warning doesn't stop the hub loading. A step
left invalid errors when it would start (D5).

### D2: `[epics] pipeline` picks the preferred pipeline by org

`EpicsConfig` gains `Pipeline map[string]string` (`toml:"pipeline"`),
org to pipeline name. It is "preferred": the one the hub uses now,
and the default a later supervisor would start from.

`[epics] runner` stays and keeps its meaning. An org in `runner` but
not in `pipeline` gets the implied pipeline `{ issue = <runner> }`, so
`runner = { "fullsend-ai" = "fullsend" }` behaves exactly as now and
`runner = { "jflowers" = "claude" }` is a lean implement step with
everything else on `"agent"`. An org in both uses `pipeline`, with a
load warning. An org in neither runs every step on `"agent"`.

One resolver, `d.pipelineFor(epic, it) (name string, p
config.Pipeline)`, is the only place that answers "which pipeline".
`pieceRunner` and `fullsendOwnsPR` go through it. A later change can
let the supervisor answer instead (from the piece, the epic and past
Records), without touching the call sites.

### D3: What a pipeline governs

- **The `issue` step** of a piece of an approved epic (the rows
  `epicRows` builds, started by `startEpicPiece`).
- **The PR steps** (`review`, `feedback`, `ci`, `rebase`) of a piece's
  PR: an open PR that is the `PR` of a node in an approved epic,
  in the same repo, while that epic stays approved.

Nothing else. A plain issue or PR in the same org runs as now. The
pipeline picks who runs a step, never whether: a step runs
automatically only when `[dispatch.<task>]` says so, and a person can
still start any choice from the menu.

### D4: A lean piece's context rides the prompt's note

A lean `issue` step gets no plan file. `piecePlan` is the Plan File
Contract of `/uf.run-pipeline-plan`, and the issue prompt tells the
agent not to write spec or plan files. The context goes in the note
`lean.Prompt` already appends:

1. A new `pieceContext(e, n)` holds the text all runners share: the
   piece is part of epic E (title, phase); do only this issue; don't
   edit the epic's body to record progress (#118); on a `retry`
   verdict, the supervisor's why and hint; the epic's rules.
   `fullsendContext` and `piecePlan` are rebuilt on it, keeping their
   own framing (fullsend's footer and size cap; the plan file's
   one-line form).
2. The lean note is `pieceContext(e, n)` and then
   `d.resumeNote(m, co.Dir, ref)`, built per placement.
3. `prompts/issue.md` is unchanged.

The note names no tool (`nameguard.Check` in a test) and has a size
cap like fullsend's.

Lean PR steps on a piece's PR use their own prompts
(`lean-pr-tasks` D2) with no epic note: review threads, CI logs and the
base branch are their scope.

The note versus a `prompts/piece.md` of its own is a guess today; the
note is the cheaper start. jflowers/gh-hud#1010 tracks the
comparison, and `Record.Prompt` (D9) is what lets it tell the two
apart.

### D5: A runner that can't run errors with an alert

A step whose runner can't run doesn't start and doesn't fall back to
another runner. That covers:

- the pipeline names an agent with no `[agents.<name>]`, one that
  doesn't take the step, or one that doesn't cover the repo;
- the step is invalid (D1), e.g. `review = "claude"`;
- no machine can run it: no machine in `[agents.<name>] machines`, or
  claude is missing or logged out on every one of them.

The start returns an error naming the step, the runner and the
reason. The row is `StageNeedsYou` with that reason, and the hub
raises a new alert, `AlertRunnerUnavailable`
(`ALERT_TYPE_RUNNER_UNAVAILABLE = 11`, ref is the item's
`owner/repo#N`), once per item, step and reason. The auto pass tries
again after its usual pause and alerts again only when the reason
changes, so fixing the login lets the piece go on without another
step from you.

Full slots are not an unavailable runner. A lean step whose machines
are all busy waits (`StageWait`), as any step does, with no alert.

### D6: Runs, retries and the budget

No change to counting. A lean run's Record has `Task = issue`, so:

- `pieceRuns` counts it toward `max_runs` ("epic: N runs, still no
  PR" at `StageNeedsYou`), `max_active` and the epic's run budget.
- `lastPieceRecord` finds it, so the supervisor reviews a lean run that
  left no PR, and its `retry` hint reaches the next run through D4.
- A piece whose pipeline changed between runs has one count over all
  of them: the limit is on the piece, not the runner.

`pieceBrief` gets a framing for `rec.Harness == "lean"`: a headless
agent ran with the issue prompt and the epic's context in its note,
and it lists `Result` and the run's why. The verdicts (`retry`,
`human`, `drop`, `follow_up`) are unchanged. The supervisor's own
runs stayed on opencode at the time this change landed;
`add-claude-code-as-a-supervisor-backend` has since taken up exactly
that out-of-scope — `[supervisor.kinds.<kind>]` picks the harness per
kind, `askAgent` resolves it.

### D7: The auto pass and lean tasks

`lean-pr-tasks-FR-008` says auto-dispatch never starts a lean
`feedback`, `ci` or `rebase` run, and `TestAutoPlan_NeverLean` checks
that no `Plan` row names an agent. This change keeps the test and
narrows the rule to what the owner hasn't configured:

- **The auto pass never chooses a lean task by itself.** No
  `pipelineTasks` result, `PlanRow.Task` or `Stage.Task` names an
  agent. Rows for a piece and for a piece's PR keep the base task.
  `TestAutoPlan_NeverLean` is unchanged and still passes.
- **A configured pipeline turns a step into a lean run at start.**
  `startEpicPiece` for the `issue` step, and a new case in the auto
  pass's start switch for a piece's PR step, ask `pipelineFor` and
  dispatch `<task>@<name>` when it names an agent. That is the owner's
  choice twice over: the pipeline they configured, and the epic plan
  they approved.

A new test, `TestAutoPlan_LeanOnlyThroughPipelines`, pins the edge:
with a lean pipeline for `acme` and `[dispatch.issue]` and
`[dispatch.ci]` auto on, a plain issue and a plain red PR in `acme`
start opencode tasks; an approved epic's piece starts `issue@claude`;
a red PR that is a piece's PR starts `ci@claude`.

### D8: Fullsend inside a pipeline

`{ issue = "fullsend" }` is today's fullsend runner. `fullsendOwnsPR`
asks `pipelineFor` whether the PR's epic pipeline implements with
fullsend, instead of reading `[epics] runner` directly. Mixing
fullsend's implement step with gh-hud's PR steps is not offered: a
fullsend PR's code agent won't push over others' commits.

### D9: Records say what ran, and the verdict on it

New `Record` fields, each a new proto field on `Run` with a line in
`internal/api/convert.go`, a non-zero value in a round-trip test, and
`make proto`. Older hubs and clients ignore them.

| Field | Value |
|---|---|
| `Epic` | the approved epic's ref (`owner/repo#N`) whose pipeline started the run, for a piece's `issue` step and its PR's steps; `""` otherwise |
| `Pipeline` | the pipeline name the run started under; `""` outside an epic |
| `Prompt` | for a lean run: the prompt file and a short hash of the full prompt text (`issue.md+piece@3f2a9c1e`); `""` for opencode runs, whose command is already in `Title` |
| `PieceVerdict` | the supervisor's verdict on this run (`retry`, `human`, `drop`), copied when its review finishes |
| `PieceVerdictWhy` | its one-sentence why |

`Epic` is set from the row `startEpicPiece` was given, so it is exact
even when an issue belongs to two epics, and it outlives a dropped
piece or a re-planned epic, which the join through the plan does not.
Records from before this change lack it; a report over them still
joins through the plan.

`PieceVerdict` exists because `Epic.Reports` keeps one report per
piece: without it, a retried piece's earlier verdicts are lost, and
they are what #1010 and a later runner-choosing supervisor learn from.

With `Harness`, `Model`, `Result`, `PR` and `Usage` (#995), a run's
Record then says what context it ran in, what ran it, what it cost and
how it ended.

### D10: The piece's PR follow-through

With the default pipeline, nothing changes: the PR's steps run on
opencode as for any PR. With a pipeline that names the lean agent for
`ci`, `rebase` or `feedback`, those steps on the piece's PR run lean,
judged as `lean-pr-tasks` judges any lean PR task (the PR is the
item's own, `done` means pushed, the push keeps the pre-run head).
`review` and auto-merge are unchanged.

## Risks / Trade-offs

- **The note grows the prompt.** D4 caps it; #1010 checks whether it's
  heeded.
- **Lean PR steps run automatically.** Today they run only by hand.
  The exposure is limited to piece PRs under a pipeline the owner
  wrote, and each run is judged as strictly as a hand-started one.
- **Lean runs only on the hub by default.** With `max_concurrent = 0`
  and no worker in `[agents.<name>] machines`, a lean step can never
  place; D5 makes that an alert instead of a silent wait.
- **One count over mixed runners.** Intended, see D6.

## Open Questions

1. When should the supervisor start choosing a pipeline per piece, and
   from what signals? Needs the D9 data from enough epics first.
2. Should pipelines also govern items outside an approved epic (a
   `[dispatch] pipeline` by org)? Left out to keep the auto pass's
   lean exposure to epic pieces until the comparison is in.

Settled in review of #1001:

- A per-epic runner override: dropped; per-org preferred pipelines and
  a later supervisor choice cover it.
- The piece prompt: a note for now; jflowers/gh-hud#1010.
- No fallback when a runner can't run: error with an alert (D5).
- `Record.Epic`: added (D9).

## Migration Plan

1. Ship: no pipeline is configured, `[epics] runner` behaves as now.
2. A dotfiles PR adds `[pipelines.lean-build]` and
   `[epics] pipeline = { "jflowers" = "lean-build" }`.
3. Run a few epics; compare runs by `Pipeline`, `Harness` and step,
   and review #1010's signals.
4. Rollback: remove the `pipeline` entry. Running steps finish; the
   next start uses `"agent"`.
