# Spec Delta

## Requirement Numbering

- `supervisor-answer-FR-001` through
  `supervisor-answer-FR-004` are allocated by this
  change.
- `supervisor-answer-FR-005` through
  `supervisor-answer-FR-099` are reserved for future
  changes of the same capability.
- Sibling capabilities: none yet under `openspec/specs`;
  this delta touches no other capability.

## Purpose

The supervisor's answer parsing keeps valid decisions
that were previously lost to formatting: a bare JSON
fallback, clipped over-long summaries, and visible
refusals when both tries fail.

## ADDED Requirements

### Requirement: Bare JSON object accepted as fallback

`supervisor-answer-FR-001`

`agentJSON` MUST accept a final message that is exactly
one JSON object without a fence, in addition to the
fenced ```json block. The fenced form MUST stay
preferred.

#### Scenario: Fenced block still preferred

- **GIVEN** an agent stream whose final text contains a
  fenced ```json block with a valid decision
- **WHEN** `agentJSON` extracts the answer
- **THEN** it MUST return the fenced block's content

#### Scenario: Bare object accepted when no fence

- **GIVEN** an agent stream whose final text after
  trimming is exactly one JSON object and contains no
  fenced block
- **WHEN** `agentJSON` extracts the answer
- **THEN** it MUST return that object's text as the
  answer JSON

#### Scenario: Bare text with surrounding prose refused

- **GIVEN** an agent stream whose final text is prose
  plus a JSON object plus more prose
- **WHEN** `agentJSON` extracts the answer
- **THEN** it MUST refuse with "no fenced json block" or
  equivalent

### Requirement: Over-long summary clipped not refused

`supervisor-answer-FR-002`

When a supervisor or release answer's `summary` exceeds
300 characters, the system MUST clip it to 300 with a
note (e.g. `… [clipped]`) and accept the answer. All
other validation MUST stay as strict as before.

#### Scenario: Over-long summary clipped

- **GIVEN** a valid `release` answer with a 400-char
  summary and an otherwise valid tag
- **WHEN** the answer is validated
- **THEN** it MUST be accepted, its stored summary
  MUST be 300 chars or less, and MUST contain a
  clipping marker

#### Scenario: Other bounds still refuse

- **GIVEN** an answer with more than 5 options or an
  invalid `tag` or `fix_pr`
- **WHEN** the answer is validated
- **THEN** it MUST be refused, even though summary
  clipping exists

### Requirement: Both refusals visible after two failures

`supervisor-answer-FR-003`

When both supervisor attempts are refused, the case's
proposal MUST show the actual refusal reasons from both
attempts, not a generic "found no answer" alone.

#### Scenario: Two refusals surfaced

- **GIVEN** a first answer refused for "summary over
  300" and a retry refused for "no fenced json block"
- **WHEN** the run finishes with no valid answer
- **THEN** the case note MUST contain both refusal
  texts and the proposal MUST be `NoAnswer` with those
  reasons

#### Scenario: Single refusal still shown

- **GIVEN** only one attempt was made and it was
  refused
- **WHEN** the run finishes
- **THEN** the note MUST contain that one refusal text

### Requirement: 2026-12-26 release replay yields v0.8.1

`supervisor-answer-FR-004`

Replaying the two 2026-12-26 release answers in order
(first: over-long summary with fence; second: correct
bare JSON without fence) MUST result in a `release`
decision with tag `v0.8.1`.

#### Scenario: Golden replay

- **GIVEN** the recorded first answer (fenced JSON,
  summary >300 chars, kind `release`, tag `v0.8.1`)
  and second answer (bare JSON object, same fields,
  summary within bound)
- **WHEN** the supervisor run processes them as its
  two attempts for a `release_due|gh-hud|v0.8.0` case
  where `v0.8.1` is the next tag
- **THEN** the resulting decision MUST have kind
  `release`, tag `v0.8.1`, and MUST NOT be `NoAnswer`

## MODIFIED Requirements

None.

## REMOVED Requirements

None — no removals.
