# Spec Delta

## Requirement Numbering

- `lean-epic-runner-FR-001` … `lean-epic-runner-FR-008` are allocated
  by this change.
- `lean-epic-runner-FR-009` … `lean-epic-runner-FR-020` are reserved
  for future requirements.
- Sibling capabilities: lean-pr-tasks (its FR-008 gains the exception
  in FR-007 here); run-record-harness (its fields are what FR-005 and
  the comparison read).

## Purpose

The owner can have an approved epic's pieces implemented by the lean
agent, chosen by org, while every limit, pause and review of a piece
works as for opencode, and the piece's PR is followed through as any
PR is.

## ADDED Requirements

### Requirement: The runner may name an agent

`lean-epic-runner-FR-001`

`[epics] runner` MUST accept, besides `"agent"` and `"fullsend"`, the
name of an `[agents.<name>]` entry. An org the map doesn't name MUST
run `"agent"`. Config loading MUST warn, without failing, about a
value that is neither a fixed runner nor a configured agent, and about
a named agent that doesn't take `issue`.

#### Scenario: Default config

- **GIVEN** `[epics]` with no `runner`
- **WHEN** an approved epic's piece starts
- **THEN** the opencode `issue` task runs it

#### Scenario: Org names the agent

- **GIVEN** `runner = { "acme" = "claude" }` and `[agents.claude]`
  covering `acme/r`
- **WHEN** a piece in `acme/r` starts
- **THEN** `issue@claude` runs it

#### Scenario: Unknown agent

- **WHEN** config sets `runner = { "acme" = "nobody" }` and no
  `[agents.nobody]`
- **THEN** loading warns naming `acme` and `nobody`, and succeeds

### Requirement: A lean piece gets the epic's context

`lean-epic-runner-FR-002`

A lean piece's prompt MUST carry, after the issue prompt: the epic and
phase it belongs to, that it does only this issue, that it doesn't
edit the epic's body to record progress, the epic's rules, the
supervisor's why and hint after a `retry` verdict, and the resume
note for its checkout. A plan file MUST NOT be written for it. The
context MUST pass `nameguard.Check`.

#### Scenario: Retry with a hint

- **GIVEN** a piece whose last run got `retry` with hint "run the
  migration first"
- **WHEN** its next lean run starts
- **THEN** the prompt holds that hint and the epic's rules, and the
  checkout has no piece plan file

### Requirement: Lean pieces run where the agent runs

`lean-epic-runner-FR-003`

A lean piece MUST be placed only on a machine its agent's `machines`
names and where claude is installed and logged in, and MUST follow the
item's label rules as any placement does.

#### Scenario: Claude logged out on the only machine

- **GIVEN** `[agents.claude] machines = ["hub"]` and claude logged out
  on the hub
- **WHEN** a lean piece is next
- **THEN** it doesn't start, and the piece's note says why

### Requirement: No fallback to opencode

`lean-epic-runner-FR-004`

A piece whose runner names an agent that can't take it (not
configured, doesn't take `issue`, doesn't cover the repo, or no
machine can run it) MUST NOT start on opencode. It MUST pause as a
failed auto start does, with the reason on its row.

#### Scenario: Agent doesn't cover the repo

- **GIVEN** `runner = { "acme" = "claude" }` and `[agents.claude]`
  covering only `acme/other`
- **WHEN** a piece in `acme/r` is next
- **THEN** no run starts, and the row gives `[agents.claude]`'s reason

### Requirement: Lean runs count as the piece's runs

`lean-epic-runner-FR-005`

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

`lean-epic-runner-FR-006`

When a lean piece run ends without a PR and the supervisor is on, the
supervisor MUST review it, and its brief MUST say the run was the
lean agent's and give its result and reason. The review itself MUST
run on opencode.

#### Scenario: Failed lean run

- **GIVEN** a lean run that ended `failed` with why "tests need a
  database"
- **WHEN** the supervisor reviews it
- **THEN** the brief names the lean agent and holds that why

### Requirement: The auto pass never picks a lean task itself

`lean-epic-runner-FR-007`

An auto plan row's task MUST NOT name an agent. The auto pass MUST start a
lean task only for an approved epic's piece whose org's runner names
the agent.

#### Scenario: Plain issue in a lean org

- **GIVEN** `runner = { "acme" = "claude" }` and `[dispatch.issue]`
  auto on for `acme`
- **WHEN** the auto pass starts a plain issue in `acme/r`
- **THEN** it runs the opencode `issue` task

#### Scenario: Piece in the same org

- **GIVEN** the same config and an approved epic with a ready piece in
  `acme/r`
- **WHEN** the auto pass starts the piece
- **THEN** it runs `issue@claude`, and the plan row's task is `issue`

### Requirement: The piece's PR is followed through as any PR

`lean-epic-runner-FR-008`

A PR a lean piece run opened MUST get the same auto rows (review,
feedback, ci, rebase, auto-merge) as a PR an opencode piece run
opened, and they MUST run on opencode.

#### Scenario: Review on a lean piece's PR

- **GIVEN** a lean piece run opened PR 40 closing the piece's issue
- **WHEN** the auto pass plans PR 40
- **THEN** its review row is the opencode `review` task
