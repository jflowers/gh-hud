# Spec Delta

## Requirement Numbering

- `run-record-harness-FR-001` … `run-record-harness-FR-004` are
  allocated by this change.
- `run-record-harness-FR-005` … `run-record-harness-FR-015` are
  reserved for future requirements.

## Purpose

Every dispatched run's Record says which harness and model ran it,
how it ended, what it pushed to and what it spent, so uf and lean runs
of the same task can be compared from state.json and the hub API.

## ADDED Requirements

### Requirement: Every run names its harness

`run-record-harness-FR-001`

A new Record MUST set `Harness` to `"opencode"` or `"lean"` at launch.
An empty `Harness` MUST mean only "recorded before this field".

#### Scenario: Opencode run

- **WHEN** the opencode `feedback` task is dispatched
- **THEN** its Record's Harness is `opencode` and Agent is empty

#### Scenario: Lean run

- **WHEN** `issue@claude` is dispatched
- **THEN** its Record's Harness is `lean` and Agent is `claude`

### Requirement: A finished run records its result, PR and head

`run-record-harness-FR-002`

A finished run MUST record `Result` (`done`, `nothing` or `failed`;
empty when unknown), `PR` (the PR it opened or pushed to, 0 for none),
`EndHead` (40 hex characters) and `Model`; a `feedback` run MUST also
record `Round` and `DispatchCorrelation`.

#### Scenario: Lean issue run

- **GIVEN** a lean run that opened PR 40 and ended `done`
- **WHEN** it is reaped
- **THEN** Result is `done`, PR is 40, EndHead is the pushed head and
  Model is the model from the log's init event

#### Scenario: Feedback run keeps its review dispatch

- **GIVEN** the run's checkout holds a review dispatch artifact for
  the PR with correlation id C
- **WHEN** a `feedback` run starts there
- **THEN** its Record's DispatchCorrelation is C, and it is empty
  when no such artifact is there

#### Scenario: Unknown outcome

- **WHEN** a run's outcome can't be read
- **THEN** Result is empty, never `failed`

### Requirement: Lean runs record usage

`run-record-harness-FR-003`

A finished lean run MUST fill `Usage` from the log's `result` event:
tokens, cost, turns as Steps, and Sessions 1. A log with no `result`
event MUST leave `Usage` nil.

#### Scenario: Result event present

- **GIVEN** a result event with 12 turns and cost 0.42
- **WHEN** the run is reaped
- **THEN** Usage.Steps is 12 and Usage.Cost is 0.42

### Requirement: The fields travel to clients

`run-record-harness-FR-004`

Each new field MUST be a new proto field on `Run`, converted in both
directions, and a client MUST work with a hub that doesn't send it.

#### Scenario: Round trip

- **WHEN** a Record with every new field set goes to proto and back
- **THEN** every field is equal

## MODIFIED Requirements

None.

## REMOVED Requirements

None — no prior requirements are removed.
