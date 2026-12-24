# Spec Delta

## Requirement Numbering

- `release-gate-approval-FR-001` … `release-gate-approval-FR-005` are
  allocated by this change.
- `release-gate-approval-FR-006` … `release-gate-approval-FR-010` are
  reserved for future requirements.

## Purpose

A release the owner cuts through gh-hud gets past its environment's
required review without a trip to GitHub; every other release run
waiting on a review waits on the owner, who sees it in gh-hud with why
and approves or rejects it there.

## ADDED Requirements

### Requirement: A cut is found exactly

`release-gate-approval-FR-001`

When the release workflow declares a `nonce` workflow_dispatch input,
a cut MUST send a random nonce with the tag and MUST take as its run
only a run whose `display_title` carries that nonce. A workflow
without the input MUST dispatch as before, and its run MUST NOT be
approved automatically.

#### Scenario: Two dispatches of one commit

- **GIVEN** a gated workflow and two runs on the plan's commit at the same moment
- **WHEN** the cut looks for its run
- **THEN** it takes the run whose name carries its nonce

### Requirement: The owner's cuts are recorded and survive a restart

`release-gate-approval-FR-002`

The hub MUST record a cut only when the caller was the owner the
boundary vouched for, with repo, workflow, tag, head, nonce, run ID,
caller, time and approvals, write the records atomically, and drop
them after 7 days.

#### Scenario: Approval after a restart

- **GIVEN** a cut recorded before the hub restarts
- **WHEN** its run waits on review after the restart
- **THEN** the hub approves it, and saves that it did

### Requirement: Approve only when every rule holds

`release-gate-approval-FR-003`

The hub MUST approve a waiting deployment only when the run is a
recorded owner cut's; its actor and triggering actor are the token's
login; its name carries the cut's nonce and tag, and it is of the
recorded workflow and commit; each environment is one repos.yaml names
for the repo and the token can approve; the tag points at the plan's
commit and no finished job failed; the cut is under 24 hours old; and
that environment wasn't already approved on that attempt. Otherwise it
MUST NOT approve, and MUST NOT reject.

#### Scenario: Any rule broken

- **GIVEN** a waiting run for which one rule fails
- **WHEN** the gate passes over the repo
- **THEN** nothing is reviewed and the run is listed with the rule's reason

### Requirement: What waits is shown, with why

`release-gate-approval-FR-004`

Every run waiting on a review in a repos.yaml repo that the hub didn't
approve MUST be listed with who started it, its tag, its environments
and the reason, and the hub MUST alert once per run attempt that
starts waiting.

#### Scenario: A gh ship release waits

- **GIVEN** a release run dispatched outside gh-hud waiting on review
- **WHEN** the watcher reads the repo
- **THEN** the Releases snapshot, hud_attention and the Mac menu list it with "not cut by gh-hud"

### Requirement: Only the owner approves or rejects by hand

`release-gate-approval-FR-005`

Approving or rejecting a waiting run MUST be the owner's alone: the
agent token MUST be refused at its partition and by the handler, an
unvouched caller MUST fail closed, and MCP MUST offer no tool for it.

#### Scenario: The agent token asks

- **GIVEN** a caller holding the agent token
- **WHEN** it calls ApproveReleaseRun or RejectReleaseRun
- **THEN** it is refused PERMISSION_DENIED and the hub reviews nothing
