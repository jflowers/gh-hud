# Spec Delta

## Requirement Numbering

- `epic-pipeline-routing-FR-001` … `epic-pipeline-routing-FR-009`
  are allocated by this change.
- `epic-pipeline-routing-FR-010` … `epic-pipeline-routing-FR-025`
  are reserved for future requirements.
- Sibling capabilities: lean-epic-runner — this change modifies its
  FR-002 (pipeline choice by org), FR-006 (runner-unavailable
  alert) and FR-011 (records say what ran) through
  `specs/lean-epic-runner/spec.md`.

## Purpose

Lets an epic choose which pipeline runs its pieces, so an org can
default to one pipeline while selected epics run another.

## ADDED Requirements

### Requirement: Epic label maps to pipeline

`epic-pipeline-routing-FR-001`

The system SHALL allow a label on an epic issue, mapped to a
pipeline name in `[epics.labels]`, to select the pipeline for all
pieces of that epic and their PRs.

#### Scenario: Label on epic picks pipeline for piece

- **GIVEN** `[epics.labels]` maps label `lean` to pipeline
  `lean-build`
- **WHEN** an epic with label `lean` has a piece `owner/repo#10`
  become ready
- **THEN** the system starts the issue step with `lean-build`

#### Scenario: Label on epic picks pipeline for piece PR

- **GIVEN** an approved epic whose label maps to a pipeline
- **WHEN** a PR of one of its pieces in the same repo runs its PR
  steps
- **THEN** the PR steps run under that pipeline

### Requirement: Label matching is normalized and label text is data

`epic-pipeline-routing-FR-002`

The system SHALL match an epic's labels against `[epics.labels]`
ignoring case and surrounding space, and SHALL treat label text and
pipeline names as data that never reaches a command, path, or API
URL.

#### Scenario: Case and space variants match the mapped label

- **GIVEN** `[epics.labels]` maps `lean`
- **WHEN** an epic carries the label `Lean ` (different case,
  surrounding space)
- **THEN** the label matches and its pipeline applies

#### Scenario: Unmapped label never affects routing

- **GIVEN** an epic label that matches no `[epics.labels]` entry
- **WHEN** a piece of that epic becomes ready
- **THEN** the label is ignored and the piece runs under the org or
  default pipeline

#### Scenario: Label text appears in reasons as plain data

- **GIVEN** a start that failed on a label mapping
- **WHEN** the alert or reason names the label and pipeline
- **THEN** the label text appears as plain text and is never
  interpreted as or interpolated into a command, path, or URL

### Requirement: Label takes precedence over org and default

`epic-pipeline-routing-FR-003`

The system SHALL resolve the pipeline in order: an epic-label
mapping, then `[epics] pipeline` for the piece repo's org, then the
default pipeline.

#### Scenario: Label overrides org pipeline

- **GIVEN** `[epics] pipeline` maps `jflowers` to `agent-heavy` and
  `[epics.labels]` maps the epic's label to `lean-build`
- **WHEN** a piece in `jflowers/foo` starts
- **THEN** the piece runs on `lean-build`

#### Scenario: Org pipeline used when no label applies

- **GIVEN** `[epics] pipeline` maps `jflowers` to `lean-build`
- **WHEN** a piece in `jflowers/foo` starts and the epic has no
  label that maps to a pipeline
- **THEN** the piece runs on `lean-build`

#### Scenario: Default when neither label nor org applies

- **GIVEN** no `[epics.labels]` entry matching the epic's labels
  and no `[epics] pipeline` entry for the piece repo's org
- **WHEN** a piece starts
- **THEN** the piece runs on the `default` pipeline (every step on
  `agent`)

#### Scenario: Both together do not merge

- **GIVEN** a label mapping and an org mapping that name different
  pipelines
- **WHEN** a piece starts
- **THEN** only the label's pipeline is used

### Requirement: Undefined pipeline name fails closed

`epic-pipeline-routing-FR-004`

The system SHALL NOT start a piece whose epic label maps to a
pipeline name that no `[pipelines.<name>]` defines.

#### Scenario: Label maps to missing pipeline

- **GIVEN** `[epics.labels]` maps label `lean` to
  `does-not-exist`, which no `[pipelines.<name>]` defines
- **WHEN** a piece of the epic becomes ready
- **THEN** the piece does not start, the row is `needs-you` with
  the reason, and the existing `runner-unavailable` alert is raised

### Requirement: Conflicting labels fail closed

`epic-pipeline-routing-FR-005`

The system SHALL NOT start a piece whose epic has two labels that
map to different pipelines.

#### Scenario: Two labels map to different pipelines

- **GIVEN** `[epics.labels]` maps `lean` to `lean-build` and `full`
  to `fullsend-build`, and an epic carries both labels
- **WHEN** a piece of the epic becomes ready
- **THEN** the piece does not start and the hub raises the
  `runner-unavailable` alert with the conflict reason

#### Scenario: Two labels map to same pipeline allowed

- **GIVEN** `[epics.labels]` maps `lean` and `also-lean` to
  `lean-build`, and an epic carries both labels
- **WHEN** a piece of the epic becomes ready
- **THEN** the piece runs on `lean-build`

### Requirement: Unconfirmed epic labels fail closed

`epic-pipeline-routing-FR-006`

The system SHALL NOT start a piece whose epic's labels are not
confirmed (`LabelsKnown==false`) or whose epic cannot be found by
ref; the piece stays `needs-you` and the existing
`runner-unavailable` alert is raised with the reason.

#### Scenario: Epic not yet refreshed blocks the piece

- **GIVEN** a piece whose epic has not been refreshed yet (its
  labels are `LabelsKnown==false`)
- **WHEN** the piece becomes ready
- **THEN** the piece does not start, the row is `needs-you` with
  the reason, and the `runner-unavailable` alert is raised

#### Scenario: Epic missing from the dispatcher's store

- **GIVEN** a piece whose epic cannot be found by ref
- **WHEN** the piece becomes ready
- **THEN** the piece does not start, the row is `needs-you` with
  the reason, and the `runner-unavailable` alert is raised

### Requirement: Review step always runs on agent

`epic-pipeline-routing-FR-007`

The system SHALL run the `review` step on `agent` regardless of the
pipeline chosen for the epic.

#### Scenario: Pipeline names other runner for review ignored

- **GIVEN** a pipeline mapped from an epic label that sets
  `review = "claude"`
- **WHEN** config loads and the piece starts
- **THEN** the load warns, the step is invalid, and starting it
  raises `runner-unavailable`

### Requirement: Pipeline choice is visible

`epic-pipeline-routing-FR-008`

The system SHALL surface the chosen pipeline name and why it was
chosen (label, org, or default) in the Plan tab, in `gh-hud epic
list`, and on the run record. The reason SHALL name its source and
its pipeline: `label:<label> → <pipeline>`, `org:<org> →
<pipeline>`, or `default`.

#### Scenario: Plan tab shows pipeline and reason

- **GIVEN** a piece shown in the Plan tab
- **WHEN** its pipeline was chosen
- **THEN** the row shows the pipeline name and its source label,
  org, or default in the reason format above

#### Scenario: Epic listing shows pipeline and reason

- **GIVEN** an epic whose label `lean` selects `lean-build`
- **WHEN** `gh-hud epic list` shows it
- **THEN** it names `lean-build` and that it came from label `lean`

#### Scenario: Run record shows pipeline and reason

- **GIVEN** a piece run started under a pipeline chosen by label or
  org
- **WHEN** the run record is stored
- **THEN** it carries that pipeline name and its source reason

#### Scenario: Alert names the exact failure

- **GIVEN** a start that failed for an undefined or conflicting
  label mapping
- **WHEN** the alert is raised
- **THEN** it names the label(s) and the missing or conflicting
  pipeline name

### Requirement: No per-piece or supervisor choice

`epic-pipeline-routing-FR-009`

The system SHALL NOT allow a piece's own labels or the supervisor
to choose a pipeline; pipeline choice is only by the epic's labels
or its org.

#### Scenario: Piece label does not affect pipeline

- **GIVEN** a piece issue with label `lean` whose epic has no
  mapped label
- **WHEN** the piece starts
- **THEN** the piece runs under the org or default pipeline, not
  `lean-build`

## MODIFIED Requirements

None. This capability is new; the modifications this change makes
to `lean-epic-runner` FR-002, FR-006 and FR-011 live in
`specs/lean-epic-runner/spec.md`.

## REMOVED Requirements

None — no prior requirements are removed.
