# Design

## Context

- `internal/config/pipelines.go` defines `Pipeline` (`[pipelines.<name>]` → runner per step), `EpicsConfig.Pipeline` (`[epics] pipeline` org→pipeline name), and `PipelineFor(repo)` which resolves org → pipeline → `runner:` shorthand → `default`. Load warns about missing pipelines and orgs in both `runner` and `pipeline`.
- `internal/dispatch/pipelines.go` defines `pipelineFor(_ string, it model.Item)` (currently ignores its epic arg and delegates to `EpicsConfig.PipelineFor(it.Repo)`), `stepTask`/`startPieceStep`/`startEpicPiece` and the `runnerUnavailableError` → `RunnerDown` → `ALERT_TYPE_RUNNER_UNAVAILABLE` path. `review` is already forced to `agent` in `checkPipelineSteps`/`stepTask`.
- An epic issue's labels are not stored on `epic.Epic` today. Node `Labels` come from `Refresh` via `Fact.Labels`; epic status is refreshed separately. `internal/config/epic_plan.go` and `internal/hub/alerts.go` create the plan-row note and alert for runner failures.
- `Run` already carries `pipeline` and `epic` (proto `Run.pipeline`/`epic` → `internal/api/convert.go`), and `PlanRow` carries `epic`/`rule`. See proposal for motivation; specs for behavioral contract.

## Goals / Non-Goals

**Goals:**

- Let an epic's label pick the pipeline for all its pieces and their PRs, with a clear precedence.
- Fail loudly with the existing `runner-unavailable` alert when the choice is undefined or ambiguous, and surface the chosen pipeline and its reason everywhere the plan is shown.
- Keep the change reversible by config alone.

**Non-Goals:**

- Per-piece pipeline choice (a piece's own labels never pick).
- Letting the supervisor choose a pipeline — the hub stays the only resolver (Constitution IV).
- Changing what `review` means.

## Decisions

### D1: New table `[epics.labels]` maps label to pipeline name

```toml
[epics.labels]
lean = "lean-build"
```

`EpicsConfig` gains `Labels map[string]string` (`toml:"labels"`). Keys are GitHub label names, values are `[pipelines.<name>]` names. Matching ignores case and surrounding space, like every other label rule in the repo (`config.normalizeLabelRules`, `dispatch` placement by label). A label not in the table never affects routing.

*Why a separate table:* `[epics] pipeline` is already org→pipeline. Reusing it would mix two domains (org name vs label name) in one map and make warnings ambiguous. A dedicated table keeps validation precise.

*Alternative considered:* a per-epic override file or an annotation in the epic body — rejected: labels are already fetched for every epic, are visible in GitHub, and need no new fetch.

### D2: Resolution order is label → org → default, in one resolver

`EpicsConfig.PipelineFor` becomes `PipelineFor(epicLabels []string, repo string) (name string, p Pipeline, reason string, ok bool)` and `Dispatcher.pipelineFor(epicRef string, it model.Item)` looks up the epic by ref, reads its stored labels, intersects them with `EpicsConfig.Labels`, and returns the single matching pipeline when exactly one distinct pipeline name is found.

- If no epic label matches, fall back to the existing org lookup (`orgKey(c.Pipeline, owner)` → `c.Pipelines[name]` → org `Runner` shorthand → `DefaultPipeline`).
- If one distinct pipeline name is found among the epic's labels, that is the choice (even if several labels map to the same pipeline).
- If two labels map to two different pipeline names, or a matched label names a pipeline no `[pipelines.<name>]` defines, return `ok=false` with a reason naming the labels and pipeline(s).
- If the epic's labels are not confirmed (`LabelsKnown==false`) or the dispatcher cannot find the epic by ref, return `ok=false` with a reason saying so (`epic labels not confirmed`, `epic not found`); the piece waits for the next epic refresh instead of starting on an unconfirmed choice (Constitution III).

*Why one resolver:* design D2 of `lean-epic-runner` made `pipelineFor` the single place answering "which pipeline". `pieceRunner`, `fullsendOwnsPR`, `startEpicPiece`, and `startPieceStep` all go through it, so only the resolver changes.

### D3: The epic's labels are stored on `epic.Epic`

`epic.Epic` gains `Labels []string` and `LabelsKnown bool`, populated during the epic status refresh that already fetches the epic issue (same path that fills `Held`). `PipelineFor` reads them. An epic whose labels are not confirmed — refresh not run yet, failed, or the dispatcher cannot find the epic by ref — does not fall back to org or default: the piece does not start, its plan row is `needs-you`, and the existing `runner-unavailable` alert says why. The next refresh confirms the labels and the piece starts on the right pipeline. This mirrors `Node.LabelsKnown` for storage only; routing on unconfirmed labels would act on missing information, which Constitution III forbids.

*Alternative considered:* re-fetching the epic's labels from `model.Item` at dispatch time — rejected: the epic issue is not in `items`; only the pieces are. Treating `LabelsKnown==false` as "no label" and falling through to org/default — rejected: it starts the piece on an unconfirmed pipeline choice (Constitution III).

### D4: Undefined and conflicting labels reuse the runner-unavailable path

`stepTask` already returns `&runnerUnavailableError{Step: step, Runner: name, Why: "..."};` when `!ok`. `D2`'s `ok==false` now carries `Why` like `label "lean" maps to "nope", which no [pipelines.nope] defines` or `labels "a"→"p1" and "b"→"p2" conflict`. `noteRunner`/`RunnersDown` alert on `owner/repo#N` with that text; `Plan.epicRows` renders the stage as `NeedsYou` with the same reason. No fallback pipeline is tried.

*Why reuse:* the issue's Done-when explicitly requires the existing runner-unavailable alert, not a new alert type or a silent fallback.

### D5: `review` stays on `agent` regardless of pipeline

No code change. `checkPipelineSteps`/`stepWarning` already warn `review = "claude"` and `stepTask` errors `review always runs on agent`. A label-picked pipeline with a bad `review` entry still fails at start with the same error and alert, exactly as an org-picked one does.

### D6: Visibility is three places, one new reason field

- **Plan tab**: `PlanRow` gains `Pipeline string` and `PipelineReason string` (`"label:lean → lean-build"`, `"org:jflowers → lean-build"`, `"default"`). `Dispatcher.Plan`/`epicRows` fill them from `pipelineFor` alongside `Stage`. The TUI renders them as `pipeline (reason)` next to the task, or in `Note` when the stage is `NeedsYou`.
- **Epic listing**: `cmd/gh-hud/epic.go` `epic list` prints the same `pipeline (reason)` beside each epic, derived from `EpicsConfig` + the epic's labels (no extra fetch).
- **Run record**: `Record` already has `Pipeline`; add `PipelineReason string` and persist it via `tagRun`. `proto` adds `Run.pipeline_reason` (additive, `internal/api/convert.go` line, round-trip test non-zero, `make proto`).

*Why three places:* the issue lists each explicitly; sharing the `reason` string keeps them consistent.

### D7: Config validation warns, dispatch fails

- **Load-time**: `checkEpicLabels(cfg)` warns for each ` [epics.labels] k = "v"` where `v` is not a `[pipelines.<name>]` — same wording as `checkEpicPipelines` (`…which no [pipelines.v] defines`). It also warns about labels that differ only in case.
- **Start-time**: undefined or conflicting labels are not a load error; they are per-epic start errors (an epic can be enrolled before its pipeline is added). This matches how a missing `[epics] pipeline` target is warned at load but fails only when a piece would start.

## Risks / Trade-offs

- **Epic labels are eventually consistent** — a label added, changed or removed on GitHub routes only after the next epic refresh (minutes). Until the labels are confirmed the piece waits in `needs-you` with the `runner-unavailable` alert saying why, so no piece starts on an unconfirmed choice; a label edited between refreshes keeps routing the old way until the next refresh confirms it, and the run record's reason names the pipeline actually used.
- **Two labels that map to the same pipeline are not a conflict** — intentional so an epic can carry both `lean` and `lean-again` without error; the resolver dedups pipeline names before comparing.
- **Case-insensitive matching can hide typos** (`Lean` vs `lean`) — consistent with every other label match in the codebase; exact label text is shown in the reason string.
- **New proto field needs client coexistence** — additive field with `make proto` and a round-trip test with non-zero value; older hubs/clients ignore it (Constitution IV).
- **More states to test** — every Done-when case is a scenario in `specs/epic-pipeline-routing/spec.md`; tasks carry them as named test cases.

## Migration Plan

1. Ship code and config: no `[epics.labels]` in `config.toml` → behavior unchanged (`PipelineFor` falls through to org/default).
2. Dotfiles PR adds `[epics.labels]` and a `[pipelines.<name>]` entry; existing epics with that label start using it on next refresh; PR steps of their pieces follow.
3. Rollback: remove the label from the epic or delete the `[epics.labels]` entry; running steps finish, next start uses org/default. No data migration; persisted `Record.PipelineReason` from old runs stays readable.

## Open Questions

None. Where a detail would change the spec (e.g., whether `labelsUnknown` blocks a start by label), it is resolved here and pinned in tasks.

