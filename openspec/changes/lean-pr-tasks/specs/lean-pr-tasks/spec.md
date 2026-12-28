# Spec Delta

## Requirement Numbering

- `lean-pr-tasks-FR-001` … `lean-pr-tasks-FR-012` are allocated by
  this change.
- `lean-pr-tasks-FR-013` … `lean-pr-tasks-FR-020` are reserved for
  future requirements.
- Sibling capabilities: dispatch-lean-lifecycle; lean-issue-batches
  (its task becomes a `tasks` value, design D1).

## Purpose

A person can hand a PR's next step (feedback, ci or rebase) to the
lean agent, and the hub judges and records that run as strictly as an
issue run.

## ADDED Requirements

### Requirement: An agent takes only the tasks its config lists

`lean-pr-tasks-FR-001`

The lean agent MUST be offered and placed for a task only when the
task's base is in its `tasks` list and its coverage covers the repo.
`tasks` MUST default to `["issue"]`, and config loading MUST refuse
an unknown value or `review`.

#### Scenario: Default config offers no PR task

- **GIVEN** `[agents.claude]` with no `tasks` that covers the repo
- **WHEN** the hub lists choices for an open PR there
- **THEN** no `@claude` choice appears

#### Scenario: Listed PR task is offered

- **GIVEN** `tasks = ["issue", "feedback"]`
- **WHEN** the hub lists choices for a PR with change requests
- **THEN** `feedback@claude` appears and `ci@claude` does not

#### Scenario: Review is refused

- **WHEN** config sets `tasks = ["review"]`
- **THEN** loading fails naming `[agents.claude]` and `review`

### Requirement: A PR task runs on the PR's head

`lean-pr-tasks-FR-002`

A lean `feedback`, `ci` or `rebase` run MUST start in a checkout on
the PR's head branch, as the opencode run of the same task does.

#### Scenario: Lean ci checks the PR out first

- **WHEN** `ci@claude` is dispatched on a PR
- **THEN** the checkout is on the PR head before the agent starts

### Requirement: Each task has its own prompt

`lean-pr-tasks-FR-003`

The prompt MUST be the one for the run's base task; an unknown task
MUST be refused, never given another task's prompt. Prompts MUST NOT
name the tool.

#### Scenario: Unknown task

- **WHEN** a prompt is requested for a task with no prompt
- **THEN** it returns an error and no run starts

### Requirement: Nothing-to-do is its own result

`lean-pr-tasks-FR-004`

A run ending `run-result: {"status": "nothing", …}` MUST be recorded
with `Result = "nothing"`, distinct from `done` and `failed`, and MUST
count as success for retries, once FR-011's check has passed.

#### Scenario: CI already green

- **GIVEN** a `ci@claude` run that pushed nothing on a head whose
  checks passed
- **WHEN** it ends with status `nothing`
- **THEN** the Record's Result is `nothing`

### Requirement: A nothing claim is checked against GitHub

`lean-pr-tasks-FR-011`

The hub MUST check a `nothing` claim against GitHub, not take it on the
agent's word: for `ci`, the PR head's checks have not failed; for
`rebase`, the branch lacks none of its base's commits; for `feedback`,
every unresolved review thread is answered by an entry of the run's
`threads`. A claim GitHub contradicts MUST fail the run with the
reason. A claim the hub can't check MUST leave the outcome unknown,
never success.

#### Scenario: CI still red

- **GIVEN** a `ci@claude` run that pushed nothing on a head whose
  checks failed
- **WHEN** it ends with status `nothing`
- **THEN** the run fails, and the reason says the checks are failing

#### Scenario: Branch still behind

- **GIVEN** a `rebase@claude` run that pushed nothing on a branch 3
  commits behind its base
- **WHEN** it ends with status `nothing`
- **THEN** the run fails, and the reason names the base and the count

#### Scenario: Feedback left a thread open

- **GIVEN** a `feedback@claude` run that pushed nothing and listed no
  entry for an unresolved thread
- **WHEN** it ends with status `nothing`
- **THEN** the run fails, and the reason names the thread

#### Scenario: Checks still running

- **GIVEN** a `ci@claude` run that pushed nothing on a head whose
  checks are pending
- **WHEN** it ends with status `nothing`
- **THEN** the outcome is unknown, and the reason says why

### Requirement: The PR named is the item's own

`lean-pr-tasks-FR-005`

A PR-task run naming a PR other than the item MUST fail with a reason
naming both numbers.

#### Scenario: Wrong PR

- **GIVEN** `feedback@claude` on PR 12
- **WHEN** the result names PR 13
- **THEN** the run fails

### Requirement: Done means pushed

`lean-pr-tasks-FR-006`

A PR-task run reporting `done` with no commit pushed during the run
MUST fail with "reported done but pushed nothing". A run whose push
drops work reachable from the pre-run head MUST also fail: the head
after the run (`EndHead`) either descends from `StartHead`, or the
push carries the same `--force-with-lease` guarantee against it.

#### Scenario: Done with nothing pushed

- **WHEN** `rebase@claude` reports `done` and `Pushed` is empty
- **THEN** the run fails with that reason

#### Scenario: Push dropped the pre-run head

- **GIVEN** a run whose `EndHead` does not descend from `StartHead`
  and drops a commit reachable from it
- **WHEN** the run reports `done`
- **THEN** the run fails, and the reason names the dropped commits

### Requirement: Lean feedback leaves a triage artifact

`lean-pr-tasks-FR-007`

After a lean `feedback` run in a repo with the uf scaffold, the hub
MUST write one feedback-triage 1.1.0 artifact from the run's
`threads`, validated against the PR's review comments read from
GitHub, atomically, at the next free round. An invalid `threads` list
MUST write nothing and fail the artifact step with a reason.

#### Scenario: Valid decisions

- **GIVEN** a run whose `threads` name two review comments on the PR
- **WHEN** it finishes
- **THEN** `.uf/artifacts/feedback-triage/pr-<N>-round-<R>.json` holds
  both, and the Record's Round is R

#### Scenario: Comment from another PR

- **GIVEN** a `threads` entry naming a comment not on the PR
- **WHEN** the run finishes
- **THEN** no artifact is written and the outcome says why

### Requirement: The thread list is bounded and its reads fail closed

`lean-pr-tasks-FR-012`

A `threads` list with more than 100 entries, a comment named twice, or
a `why` longer than 1000 characters MUST be refused before anything is
read from GitHub. When a GitHub read or the artifact's write fails, the
hub MUST write nothing and MUST leave the run's outcome unknown, with a
reason naming the failure.

#### Scenario: Thread list too long

- **GIVEN** a run whose `threads` list has 101 entries
- **WHEN** it finishes
- **THEN** nothing is read from GitHub, no artifact is written, and
  the run fails with the count

#### Scenario: Review threads can't be read

- **GIVEN** a run whose `threads` are valid, and a GitHub read that
  fails with a rate limit
- **WHEN** it finishes
- **THEN** no artifact is written, and the outcome is unknown with the
  read's error as its reason

### Requirement: The triage artifact joins its review by time

`lean-pr-tasks-FR-010`

The artifact's envelope timestamp MUST be the time it is written, and
each item MUST carry the finding's file, its line as reviewed, and its
reviewer. The artifact MUST carry no property feedback-triage 1.1.0
doesn't define.

#### Scenario: Line moved by the fix

- **GIVEN** a thread on line 40 whose code the run moved to line 52
- **WHEN** the artifact is written
- **THEN** that item's line is 40

#### Scenario: No correlation field in the envelope

- **WHEN** the artifact is written
- **THEN** it validates against feedback-triage 1.1.0 and the dispatch
  correlation id appears only on the Record

### Requirement: Lean runs are started by hand only

`lean-pr-tasks-FR-008`

Auto-dispatch MUST NOT start a lean `feedback`, `ci` or `rebase` run.

#### Scenario: Auto pass on a red PR

- **GIVEN** `tasks` includes `ci` and `[dispatch.ci]` is on
- **WHEN** the auto pass runs on a PR with a failing check
- **THEN** it starts the opencode `ci` task, not `ci@claude`

### Requirement: Posted text names no tool

`lean-pr-tasks-FR-009`

Replies and issues a lean run posts in the bot orgs MUST pass
`nameguard.Check`.

#### Scenario: Prompts are clean

- **WHEN** each lean prompt is checked by `nameguard.Check`
- **THEN** none is refused

## MODIFIED Requirements

None.

## REMOVED Requirements

None — no prior requirements are removed.
