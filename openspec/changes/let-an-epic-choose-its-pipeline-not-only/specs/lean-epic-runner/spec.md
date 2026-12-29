# Spec Delta

## Requirement Numbering

- No new `lean-epic-runner` FR identifiers are allocated by this
  change. This delta modifies `lean-epic-runner-FR-002`, `FR-006`
  and `FR-011`.
- The new capability's requirements live in
  `specs/epic-pipeline-routing/spec.md`
  (`epic-pipeline-routing-FR-001` … `FR-009`).

## Purpose

Records how `let-an-epic-choose-its-pipeline-not-only` extends this
capability: an epic's label picks the pipeline before the org does,
label failures reuse the runner-unavailable alert without a
fallback, and records say why the pipeline was chosen.

## ADDED Requirements

None.

## MODIFIED Requirements

### Requirement: The preferred pipeline is chosen by org

`lean-epic-runner-FR-002`

A pipeline MUST be picked for an approved epic's pieces and their
PRs in this order: a label on the epic issue mapped in
`[epics.labels]`, then `[epics] pipeline` by the piece repo's org,
then the default pipeline (every step `"agent"`). An epic label that
maps to an undefined pipeline, or two labels that map to different
pipelines, MUST NOT fall back: the start fails naming the labels and
pipeline names. An epic whose labels are not confirmed, or that
cannot be found by ref, MUST NOT fall back either. An org named only
in `[epics] runner` MUST get the pipeline whose `issue` step is that
runner and whose other steps are `"agent"`. An org named in both MUST
use `pipeline`, with a load warning.

Previously: `[epics] pipeline` picked a pipeline by org only. An org
named only in `[epics] runner` got the pipeline whose `issue` step
was that runner and whose other steps were `"agent"`; an org named
in neither ran every step on `"agent"`. That bound is superseded by
`epic-pipeline-routing-FR-003`, `FR-004`, `FR-005` and `FR-006`.

#### Scenario: Label overrides org pipeline

- **GIVEN** `[epics] pipeline` maps `jflowers` to `agent-heavy` and
  `[epics.labels]` maps `lean` to `lean-build`
- **WHEN** an epic with label `lean` has a piece in `jflowers/foo`
  start
- **THEN** the piece runs on `lean-build`

#### Scenario: Runner shorthand

- **GIVEN** `runner = { "fullsend-ai" = "fullsend" }`
- **WHEN** a piece in `fullsend-ai/x` starts
- **THEN** fullsend runs it, as before this change

### Requirement: A runner that can't run errors with an alert

`lean-epic-runner-FR-006`

When a step's runner can't run (the `lean-epic-runner` design lists
the cases), or the pipeline choice itself fails — an epic label
mapping to an undefined pipeline, two labels mapping to different
pipelines, or epic labels that are not confirmed — the step MUST NOT
start on another runner or fall back to another pipeline. The start
MUST fail naming the step, runner and reason, the row MUST need you,
and the hub MUST raise a `runner unavailable` alert once per item,
step and reason. Busy machines MUST make the step wait, without an
alert.

Previously: the alert covered a step's runner being unable to run.
That bound is extended by `epic-pipeline-routing-FR-004`, `FR-005`
and `FR-006` to label-mapping failures, with no fallback.

#### Scenario: Undefined label pipeline

- **GIVEN** `[epics.labels]` maps `lean` to `does-not-exist`
- **WHEN** an epic with label `lean` has a piece start
- **THEN** no run starts, the row needs you naming the label and the
  missing pipeline, and one alert is raised

#### Scenario: Conflicting labels

- **GIVEN** `[epics.labels]` maps `lean` to `lean-build` and `full`
  to `fullsend-build`
- **WHEN** an epic carrying both labels has a piece start
- **THEN** no run starts, the row needs you naming the conflict, and
  one alert is raised

#### Scenario: Claude logged out

- **GIVEN** a lean `issue` step and claude logged out on every
  machine in `[agents.claude] machines`
- **WHEN** the piece is next
- **THEN** no run starts, the row needs you naming the logout, and
  one alert is raised

### Requirement: Records say what ran

`lean-epic-runner-FR-011`

A run started for a piece or a piece's PR MUST record `Epic` (the
epic's ref), `Pipeline` (the pipeline's name) and `PipelineReason`
(why that pipeline was chosen: label, org, or default). A lean run
MUST record `Prompt`, the prompt file and a hash of the full prompt.
When the supervisor reviews a piece run, its verdict and why MUST be
copied to that run's Record as `PieceVerdict` and `PieceVerdictWhy`.
Each field MUST travel to clients as a new proto field on `Run`.

Previously: records carried `Epic` and `Pipeline` but no reason for
the pipeline choice. That bound is extended by
`epic-pipeline-routing-FR-008`.

#### Scenario: Label-picked pipeline recorded with reason

- **GIVEN** a piece of epic `acme/r#5` whose label `lean` is mapped
  to `lean-build`
- **WHEN** its run starts
- **THEN** its Record's Epic is `acme/r#5`, Pipeline is
  `lean-build` and PipelineReason names the label

#### Scenario: Lean piece run

- **GIVEN** a lean `issue` step on a piece of epic `acme/r#5` under
  pipeline `lean-build`
- **WHEN** it starts
- **THEN** its Record's Epic is `acme/r#5`, Pipeline is
  `lean-build` and Prompt names `issue.md` with the piece note and a
  hash

## REMOVED Requirements

None — no prior requirements are removed.
