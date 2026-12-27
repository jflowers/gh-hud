# Spec Delta

## Requirement Numbering

- `lean-issue-batches-FR-001` … `lean-issue-batches-FR-009` are
  allocated by this change.
- `lean-issue-batches-FR-010` … `lean-issue-batches-FR-020` are
  reserved for future requirements.
- Sibling capability: dispatch-lean-lifecycle; this delta does not
  change the single-issue lean task.

## Purpose

The hub hands a lean agent small batches of opted-in issues in one
repo and gets back one PR per batch, inside caps a person sets, with
every batch recorded so its outcome can be measured.

## ADDED Requirements

### Requirement: Only labelled, ungated issues are candidates

`lean-issue-batches-FR-001`

An issue MUST be a batch candidate only when it is open, carries
the configured batch label, is in a repo both the lean agent and the
batch task cover, and carries neither the human-gate nor the hold
label.

#### Scenario: A held issue is skipped

- **GIVEN** two open issues with the batch label in a covered repo, one also labelled hold
- **WHEN** the hub plans batches
- **THEN** only the issue without the hold label is a candidate

#### Scenario: An uncovered repo gets nothing

- **GIVEN** a labelled open issue in a repo `[agents.claude]` does not cover
- **WHEN** the hub plans batches
- **THEN** no batch is planned for that repo

### Requirement: Marked issues are filtered by severity and reviewer

`lean-issue-batches-FR-002`

For an issue carrying a finding marker, the hub MUST drop it when
its severity is below `min_severity` or its reviewer is in
`exclude_reviewers`. A finding marker MUST match the versioned
schema this change's design defines (D3): a single HTML comment
whose fields, in order, name the finding PR's number, a severity
from CRITICAL, HIGH, MEDIUM or LOW, the reviewer's bare login, and
a repo-relative file path. An issue with no marker MUST NOT be
filtered.

#### Scenario: A LOW finding is dropped

- **GIVEN** `min_severity = "MEDIUM"` and a labelled issue whose marker says LOW
- **WHEN** the hub plans batches
- **THEN** the issue is not in any batch

#### Scenario: A hand-labelled issue passes

- **GIVEN** a labelled issue with no finding marker
- **WHEN** the hub plans batches
- **THEN** the issue is a candidate whatever the filters say

### Requirement: Batches group related issues

`lean-issue-batches-FR-003`

A batch MUST hold issues from one repo only, at most `max_issues`
of them, taken oldest group first, where issues naming the same
file form a group and a batch tops up only from groups in the same
directory.

#### Scenario: Seven issues on one file

- **GIVEN** `max_issues = 5` and seven candidates naming the same file
- **WHEN** the hub plans a batch
- **THEN** the batch holds the five oldest

### Requirement: Batches stay inside their caps

`lean-issue-batches-FR-004`

The hub MUST NOT start a batch when it would exceed
`max_per_repo_per_day` or `max_per_day` over the last 24 hours, when
no slot is free, or when the repo already has a running batch or an
open PR from an earlier batch.

#### Scenario: The repo's daily batch is used

- **GIVEN** `max_per_repo_per_day = 1` and a batch for the repo recorded 3 hours ago
- **WHEN** new candidates appear in that repo
- **THEN** no batch starts until 24 hours after the recorded one

### Requirement: Batches run only when switched on

`lean-issue-batches-FR-005`

The batch task MUST start automatically only when
`[dispatch.issue_batch] auto` is true, and MUST be startable by
hand for a repo whatever `auto` says.

#### Scenario: Shipped switched off

- **GIVEN** a config with no `[dispatch.issue_batch]` table
- **WHEN** labelled candidates exist
- **THEN** no batch starts on its own

### Requirement: A batch run is judged on its PR

`lean-issue-batches-FR-006`

A batch run MUST be OK only when the lean judge passes, the PR it
names is the operator's, open or merged, updated after the run
started, closes at least one batch issue, and its body's closed and
skipped issues match the run result.

#### Scenario: The result claims an issue the PR does not close

- **GIVEN** a run result listing #12 as closed and a PR body with no `Closes #12`
- **WHEN** the run is judged
- **THEN** the run fails with a mismatch reason

### Requirement: Skipped issues cool down

`lean-issue-batches-FR-007`

An issue a batch skipped MUST NOT be batched again within
`skip_cooldown`; after two skips it MUST be left for a person and
shown as needing them.

#### Scenario: Second skip

- **GIVEN** an issue skipped by two batch runs
- **WHEN** the hub plans batches after the cooldown
- **THEN** the issue is not a candidate and its row shows needs-you

### Requirement: Findings from batch PRs do not batch themselves

`lean-issue-batches-FR-008`

An issue whose finding marker names a PR opened by a batch run MUST
NOT be a candidate unless the batch label was applied after the
issue was created.

#### Scenario: A fix PR's finding

- **GIVEN** an issue filed with the label from the review of a batch PR
- **WHEN** the hub plans batches
- **THEN** the issue is not a candidate until a person re-applies the label

### Requirement: Every batch is recorded and marked

`lean-issue-batches-FR-009`

Each batch run MUST be recorded in state.json with its task,
agent, repo, batch issues, skipped issues and PR, and its PR body
MUST end with a hidden `lean-batch` marker carrying the record id
and naming no tool.

#### Scenario: A finished batch

- **GIVEN** a batch run that closed #3 and skipped #9
- **WHEN** it finishes
- **THEN** its record lists Batch [3 9], Skipped [9] and the PR, and the PR body ends with `<!-- lean-batch: <id> -->`
