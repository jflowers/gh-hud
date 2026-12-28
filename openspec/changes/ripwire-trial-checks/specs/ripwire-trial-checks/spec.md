# Spec Delta

## Purpose

Runs in the ripwire trial record enough about their work to compare the
arms' ok and findings rates, not only their cost.

## ADDED Requirements

### Requirement: A trial review run records what it posted

`ripwire-trial-checks-FR-001`

When a review run with an arm finishes and posted a review, the hub MUST
record the review's verdict and inline comment count, using the GitHub
query that decides whether it posted.

#### Scenario: Review with inline findings

- **WHEN** a trial review run posts a CHANGES_REQUESTED review with 3
  inline comments
- **THEN** its record's trial check holds verdict CHANGES_REQUESTED and
  findings 3

#### Scenario: Run outside the trial

- **WHEN** a review run without an arm finishes
- **THEN** no trial check is recorded

### Requirement: Trial feedback and issue runs record whether their work landed

`ripwire-trial-checks-FR-002`

The hub MUST, at most hourly, settle each finished trial feedback or
issue run that wasn't cancelled or moot: merged, closed, or open after
14 days, with the PR and the feedback rounds that followed on it.

#### Scenario: Feedback PR merged after another round

- **WHEN** a trial feedback run's PR is merged and one more feedback run
  on it started after this one
- **THEN** the record settles as merged with 1 round

#### Scenario: Issue still open after 14 days

- **WHEN** a trial issue run's issue is open 14 days after the run
- **THEN** it settles as open, with the open PR that closes it, if any

### Requirement: The check reaches clients

`ripwire-trial-checks-FR-003`

A run's trial check MUST be on the API's Run as `trial`, and unset for a
run without one.
