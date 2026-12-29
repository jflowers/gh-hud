# Proposal

## Why

`[epics] pipeline` picks a pipeline only by the org
of a piece's repo (`EpicsConfig.PipelineFor`). When
an org is switched to the lean pipeline, every epic
in that org — even those whose pieces need the uf
commands — is sent to lean, forcing an all-or-nothing
choice.

## What Changes

- A new config table `[epics.labels]` maps a label
  name on the epic issue to a pipeline name. The
  epic's labels pick the pipeline for all its pieces
  and their PRs.
- Resolution order in `pipelineFor` is: the epic's
  label, then the org's pipeline (`[epics] pipeline`
  by repo owner), then the default pipeline.
  `pipelineFor` in `internal/dispatch/pipelines.go`
  already receives the epic ref and can resolve this.
- `review` still always runs on `"agent"`, regardless
  of the pipeline chosen.
- A label that maps to an undefined pipeline, two
  labels on the same epic that map to different
  pipelines, or epic labels that are not yet confirmed
  raise the existing runner-unavailable alert (the
  piece does not fall back to another pipeline).
- The chosen pipeline and why it was chosen
  (label, org, or default) are shown in the Plan
  tab, in `gh-hud epic list`, and on the run record.
- `internal/config/pipelines.go` gains the
  label-to-pipeline mapping, validation, and load
  warnings; `internal/dispatch/pipelines.go` gains
  the label-first lookup and the conflict/undefined
  error paths into the existing alert.

Out of scope: per-piece pipeline choice, and letting
the supervisor choose a pipeline.

## Capabilities

### New Capabilities

- `epic-pipeline-routing`: an epic issue label,
  mapped to a pipeline in config, selects the
  pipeline for all of its pieces and their PRs,
  with org and default as fallbacks, conflict and
  undefined handling, and pipeline visibility in
  the Plan tab, epic listing, and run records.

### Modified Capabilities

- `lean-epic-runner-FR-002` (the preferred pipeline is chosen by
  org) gains epic-label precedence: a mapped label on the epic
  picks the pipeline first; org and default follow.
- `lean-epic-runner-FR-006` (a runner that can't run errors with
  an alert) gains the label-failure and unconfirmed-label cases:
  an undefined pipeline name, conflicting labels, and unconfirmed
  epic labels raise the same runner-unavailable alert with their
  reason, and no fallback pipeline is tried.
- `lean-epic-runner-FR-011` (records say what ran) gains the
  `pipeline_reason` field so a run record says why its pipeline
  was chosen.

### Removed Capabilities

- None — no capability is removed.

## Impact

- **Code**: `internal/config/pipelines.go` (new
  `[epics.labels]` map, `Labels` field on
  `EpicsConfig`, validation for undefined pipeline
  names and duplicate keys ignoring case),
  `internal/dispatch/pipelines.go` (label-first
  `pipelineFor`, conflict detection, reason
  threading to the plan row and run record).
- **Config**: new `[epics.labels]` table; existing
  `[epics] pipeline` and `[pipelines.<name>]`
  tables unchanged in shape.
- **UI/API**: Plan tab, `gh-hud epic list`, and
  `Run` record gain pipeline name and reason fields
  (additive proto/API fields).
- **Tests**: new coverage for label, org, default,
  both together, conflict, and undefined pipeline.
- **Documentation**: `README.md`'s config reference gains
  `[epics.labels]` with an example and the precedence note, and
  `CHANGELOG.md` gains an `[Unreleased]` entry, both in the same
  PR (per AGENTS.md and the constitution's Development Workflow).
- **Content**: label-picked pipelines change how an org adopts the
  lean pipeline; flagged as a candidate blog note for the
  Scribe/Herald backlog when this wave lands, not blocking here.

## Constitution Alignment

- **I. The Owner Decides**: satisfied. The pipeline
  choice is owner config (`[epics.labels]` and
  `[epics] pipeline`); no agent or supervisor
  picks it. The existing gate and approval rules
  for epics are unchanged.
- **II. Never Lose Work**: satisfied. A piece whose
  label is ambiguous or undefined does not start;
  the row needs you with the reason and the alert
  fires. No extra discard or overwrite path is
  added.
- **III. Fail Closed, and Say Why**: satisfied. An
  undefined pipeline name, conflicting labels, and
  epic labels that are not yet confirmed (or an
  epic the dispatcher cannot find) fail closed
  with the runner-unavailable alert and a visible
  reason, and the chosen pipeline and its source
  are surfaced in the Plan tab, epic listing, and
  run record.
- **IV. One Hub, Many Clients**: satisfied. New
  fields are additive; older clients ignore them.
  The hub remains the sole pipeline resolver.
- **V. Least Access**: satisfied. No new network
  or secret surface; label text is treated as data
  and validated before it reaches a pipeline name.
- **VI. Tests Prove Behavior**: satisfied. Behavior
  change is covered by plan-tab, epic-list, and
  run-record tests and by the per-pipeline unit
  tests for every Done-when case.
