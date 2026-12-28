# Spec Delta

## Requirement Numbering

- `lean-epic-runner-FR-001` … `lean-epic-runner-FR-011` are allocated
  by this change. They replace the FR-001 … FR-008 of the first
  version (#1001), which was never implemented.
- `lean-epic-runner-FR-012` … `lean-epic-runner-FR-025` are reserved
  for future requirements.
- Sibling capabilities: lean-pr-tasks (its FR-008 gains the exception
  in FR-007 here); run-record-harness (FR-011 adds to its fields).

## Purpose

The owner can configure, by org, a preferred pipeline that names a
runner for each step of an approved epic's pieces and their PRs, mixing
opencode (uf), fullsend and the lean agent. Every limit, pause and
review of a piece works as for opencode, a runner that can't run fails
loudly, and every run records what it ran under.

## ADDED Requirements

### Requirement: A pipeline names a runner per step

`lean-epic-runner-FR-001`

`[pipelines.<name>]` MUST map the steps `issue`, `review`, `feedback`,
`ci` and `rebase` to a runner: `"agent"`, `"fullsend"` (the `issue`
step only) or the name of an `[agents.<name>]` entry. A step left out
MUST be `"agent"`, and `review` MUST be `"agent"`. Config loading MUST
warn, without failing, about an unknown step or runner, `review` not
`"agent"`, `"fullsend"` on a PR step, and an agent that doesn't take
its step.

#### Scenario: Missing steps

- **GIVEN** `[pipelines.lean-build]` with only `issue = "claude"`
- **WHEN** its `ci` step is resolved
- **THEN** the runner is `"agent"`

#### Scenario: Lean review

- **WHEN** config sets `review = "claude"` in a pipeline
- **THEN** loading warns naming the pipeline and `review`, and
  succeeds

### Requirement: The preferred pipeline is chosen by org

`lean-epic-runner-FR-002`

`[epics] pipeline` MUST pick a pipeline by org. An org named only in
`[epics] runner` MUST get the pipeline whose `issue` step is that
runner and whose other steps are `"agent"`. An org named in both MUST
use `pipeline`, with a load warning. An org named in neither MUST run
every step on `"agent"`.

#### Scenario: Default config

- **GIVEN** no `[epics] pipeline` and no `[epics] runner`
- **WHEN** an approved epic's piece starts
- **THEN** the opencode `issue` task runs it

#### Scenario: Runner shorthand

- **GIVEN** `runner = { "fullsend-ai" = "fullsend" }`
- **WHEN** a piece in `fullsend-ai/x` starts
- **THEN** fullsend runs it, as before this change

### Requirement: A pipeline governs pieces and their PRs only

`lean-epic-runner-FR-003`

A pipeline MUST apply to the `issue` step of an approved epic's piece
and to the PR steps of a piece's PR (an open PR that is an approved
epic node's PR in the same repo), and to nothing else. It MUST pick
who runs a step, never whether the step runs.

#### Scenario: Plain PR in a lean org

- **GIVEN** a pipeline for `acme` with `ci = "claude"` and
  `[dispatch.ci]` auto on
- **WHEN** a red PR in `acme/r` that is no piece's PR is planned
- **THEN** it runs the opencode `ci` task

#### Scenario: Step turned off

- **GIVEN** the same pipeline and `[dispatch.ci]` auto off
- **WHEN** a piece's PR in `acme/r` goes red
- **THEN** no `ci` run starts automatically

### Requirement: A lean piece gets the epic's context

`lean-epic-runner-FR-004`

A lean `issue` step's prompt MUST carry, after the issue prompt: the
epic and phase it belongs to, that it does only this issue, that it
doesn't edit the epic's body to record progress, the epic's rules, the
supervisor's why and hint after a `retry` verdict, and the resume
note for its checkout. A plan file MUST NOT be written for it. The
context MUST pass `nameguard.Check`.

#### Scenario: Retry with a hint

- **GIVEN** a piece whose last run got `retry` with hint "run the
  migration first"
- **WHEN** its next lean run starts
- **THEN** the prompt holds that hint and the epic's rules, and the
  checkout has no piece plan file

### Requirement: Lean steps run where the agent runs

`lean-epic-runner-FR-005`

A lean step MUST be placed only on a machine its agent's `machines`
names and where claude is installed and logged in, and MUST follow the
item's label rules as any placement does.

#### Scenario: Worker not in the agent's machines

- **GIVEN** `[agents.claude] machines = ["hub"]` and a free worker
- **WHEN** a lean step is placed
- **THEN** it is not placed on the worker

### Requirement: A runner that can't run errors with an alert

`lean-epic-runner-FR-006`

When a step's runner can't run (design D5 lists the cases), the step
MUST NOT start on another runner. The start MUST fail naming the step,
runner and reason, the row MUST need you, and the hub MUST raise a
`runner unavailable` alert once per item, step and reason. Busy
machines MUST make the step wait, without an alert.

#### Scenario: Claude logged out

- **GIVEN** a lean `issue` step and claude logged out on every machine
  in `[agents.claude] machines`
- **WHEN** the piece is next
- **THEN** no run starts, the row needs you naming the logout, and
  one alert is raised

#### Scenario: Same reason again

- **GIVEN** that alert was raised
- **WHEN** the auto pass tries again and claude is still logged out
- **THEN** no second alert is raised

#### Scenario: Slots full

- **GIVEN** a lean step whose machines are all busy
- **WHEN** the piece is next
- **THEN** the row waits and no alert is raised

### Requirement: The auto pass never picks a lean task by itself

`lean-epic-runner-FR-007`

An auto plan row's task MUST NOT name an agent. The auto pass MUST
start a lean task only for a step a configured pipeline assigns to an
agent, on a piece or a piece's PR.

#### Scenario: Plain issue in a lean org

- **GIVEN** a pipeline for `acme` with `issue = "claude"` and
  `[dispatch.issue]` auto on for `acme`
- **WHEN** the auto pass starts a plain issue in `acme/r`
- **THEN** it runs the opencode `issue` task

#### Scenario: Piece in the same org

- **GIVEN** the same config and an approved epic with a ready piece in
  `acme/r`
- **WHEN** the auto pass starts the piece
- **THEN** it runs `issue@claude`, and the plan row's task is `issue`

### Requirement: Lean runs count as the piece's runs

`lean-epic-runner-FR-008`

A lean run on a piece MUST count toward the piece's `max_runs`, the
epic's `max_active` while it runs, and the epic's run budget, as an
opencode run does.

#### Scenario: Two lean runs, no PR

- **GIVEN** `max_runs = 2` and two finished lean runs on a piece since
  approval, neither with a PR
- **WHEN** the plan is built
- **THEN** the piece needs you with "epic: 2 runs, still no PR"

#### Scenario: A live lean run holds a slot

- **GIVEN** `max_active = 1` and a lean run live on one piece
- **WHEN** the plan is built
- **THEN** the epic's other ready pieces wait with "epic: 1 active
  (max 1)"

### Requirement: The supervisor reviews lean runs

`lean-epic-runner-FR-009`

When a lean piece run ends without a PR and the supervisor is on, the
supervisor MUST review it, and its brief MUST say the run was the
lean agent's and give its result and reason. The review itself MUST
run on opencode.

#### Scenario: Failed lean run

- **GIVEN** a lean run that ended `failed` with why "tests need a
  database"
- **WHEN** the supervisor reviews it
- **THEN** the brief names the lean agent and holds that why

### Requirement: A piece's PR steps follow its pipeline

`lean-epic-runner-FR-010`

A piece's PR step that its pipeline assigns to an agent MUST run as
`<task>@<name>` and be judged as any lean PR task is. A step assigned
to `"agent"` MUST run the opencode task. `review` MUST run on
opencode.

#### Scenario: Lean ci, uf review

- **GIVEN** a pipeline with `ci = "claude"` and a piece's PR 40 that
  is red and awaiting review
- **WHEN** the auto pass plans PR 40
- **THEN** its `ci` step starts `ci@claude` and its review step starts
  the opencode `review` task

### Requirement: Records say what ran

`lean-epic-runner-FR-011`

A run started for a piece or a piece's PR MUST record `Epic` (the
epic's ref) and `Pipeline` (the pipeline's name). A lean run MUST
record `Prompt`, the prompt file and a hash of the full prompt. When
the supervisor reviews a piece run, its verdict and why MUST be
copied to that run's Record as `PieceVerdict` and `PieceVerdictWhy`.
Each field MUST travel to clients as a new proto field on `Run`.

#### Scenario: Lean piece run

- **GIVEN** a lean `issue` step on a piece of epic `acme/r#5` under
  pipeline `lean-build`
- **WHEN** it starts
- **THEN** its Record's Epic is `acme/r#5`, Pipeline is `lean-build`
  and Prompt names `issue.md` with the piece note and a hash

#### Scenario: Verdict kept past the next run

- **GIVEN** a piece run the supervisor judged `retry`
- **WHEN** the piece's next run is reviewed `human`
- **THEN** the first run's Record still has PieceVerdict `retry`

#### Scenario: Round trip

- **WHEN** a Record with every new field set goes to proto and back
- **THEN** every field is equal
