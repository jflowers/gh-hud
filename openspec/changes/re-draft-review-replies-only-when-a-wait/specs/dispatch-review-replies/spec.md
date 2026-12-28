# Spec Delta

## Requirement Numbering

This change allocates `dispatch-review-replies-FR-001` through
`dispatch-review-replies-FR-005` for its five added
requirements. The range `dispatch-review-replies-FR-006`
through `dispatch-review-replies-FR-020` is reserved for
future changes of the `dispatch-review-replies` capability.
No sibling capabilities exist in `openspec/specs/`; this delta
touches no sibling.

## Purpose

The hub drafts replies to human review threads waiting on the
owner, and re-drafts only when the commit or a waiting thread
changes.

## ADDED Requirements

### Requirement: Re-draft stamp tracks head and waiting threads

dispatch-review-replies-FR-001

The system MUST derive the `review_reply` case stamp from the
PR's head commit and the last comment of each thread that
waits on the owner, and MUST NOT include `updatedAt`,
labels, CI results, reactions, or comments outside waiting
threads. A waiting thread whose last comment cannot be read
(empty `last` node or empty comment id) MUST make the stamp
unknown — an empty component while `ThreadOpen > 0` — so the
prior stamp is kept and no new draft run starts, mirroring
`readThreadComments`' fail-closed error path (surfacing the
gap is #998's). Thread and comment ids entering the stamp
MUST be validated to contain neither `|` nor `:` (GitHub
opaque ids are base64url-shaped); an id that fails makes the
stamp unknown the same way. When the PR's review threads
were not fully read (`ThreadsMore`), the component MUST
carry a `more` marker ahead of the pairs (e.g.
`abc|more|T1:IC_1`), so the stamp records that it was built
over a partial read; a later complete read changes the stamp
and a new draft run is eligible (surfacing the gap is
#998's). The head OID is validated the same way before
composition: a head that is not 40 hex characters reads the
stamp as unknown — the prior stamp is kept and no new draft
run starts.

#### Scenario: Stamp uses head and waiting last-comments

- **GIVEN** a PR with head `abc` and two waiting threads
  `T1` (last `IC_1`) and `T2` (last `IC_2`)
- **WHEN** the hub builds `reviewStamp`
- **THEN** the stamp equals `abc|T1:IC_1|T2:IC_2` in sorted
  thread-id order

#### Scenario: Empty waiting set

- **GIVEN** a PR with head `abc` and no waiting thread
- **WHEN** the hub builds the stamp
- **THEN** the stamp equals `abc|`

#### Scenario: Waiting thread without a readable last comment

- **GIVEN** a waiting PR with stamp `abc|T1:IC_1`
- **WHEN** a refresh returns `T1` unresolved but its `last`
  comment node is empty or its comment id is empty
- **THEN** the stamp reads as unknown (empty component with
  `ThreadOpen > 0`), the prior stamp is kept, and no new
  draft run starts

#### Scenario: An id that could corrupt the stamp

- **GIVEN** a waiting thread whose comment id contains `|`
  or `:`
- **WHEN** the hub builds the stamp
- **THEN** the stamp reads as unknown — the prior stamp is
  kept and no new draft run starts — instead of joining
  the id

#### Scenario: Threads not fully read

- **GIVEN** a waiting PR whose threads could not all be
  read (`ThreadsMore` true)
- **WHEN** the hub builds the stamp over the threads it read
- **THEN** the stamp carries the `more` marker (e.g.
  `abc|more|T1:IC_1`), and a later refresh that reads every
  thread changes the stamp and a new draft run is eligible

#### Scenario: Label change alone does not re-draft

- **GIVEN** a waiting PR with stamp `abc|T1:IC_1` and a
  pending draft
- **WHEN** a label is added and `updatedAt` advances but
  head `abc` and `T1:IC_1` stay the same
- **THEN** the stamp is unchanged and no new draft run
  starts

### Requirement: Labels, CI, and reactions do not re-draft

dispatch-review-replies-FR-002

A change that touches only labels, required-check results,
reactions, or comments in threads that do not wait on the
owner MUST NOT cause a new draft run.

#### Scenario: CI flips while draft is pending

- **GIVEN** a waiting PR with a pending draft
- **WHEN** CI moves from pending to failing (no head
  change, no waiting comment)
- **THEN** the stamp is unchanged and the pending draft
  stays

#### Scenario: Reaction on a waiting thread's comment

- **GIVEN** a waiting thread `T1` with last `IC_1` and a
  pending draft
- **WHEN** a reaction is added to `IC_1`
- **THEN** the stamp is unchanged (reactions are not
  comments)

#### Scenario: Comment outside waiting threads

- **GIVEN** a PR with waiting `T1` and an unrelated issue
  comment
- **WHEN** a new issue comment is posted (not in `T1`)
- **THEN** the stamp is unchanged

### Requirement: New head commit re-drafts

dispatch-review-replies-FR-003

When the PR's head commit OID changes, the system MUST
consider the draft lapsed and draft again if a waiting
thread remains.

#### Scenario: Push new commit

- **GIVEN** a waiting PR at head `abc` with a pending draft
- **WHEN** the head moves to `def`
- **THEN** the stamp changes and a new draft run is
  eligible

#### Scenario: Force-push back to old head with same threads

- **GIVEN** a waiting PR whose head cycles `abc` -> `def`
  -> `abc` with the same waiting `T1:IC_1`
- **WHEN** the head returns to `abc`
- **THEN** the stamp equals the earlier `abc|T1:IC_1`, the
  `def` draft lapses, and a new draft run is eligible

### Requirement: New comment in a waiting thread re-drafts

dispatch-review-replies-FR-004

When any thread that waits on the owner receives a new last
comment, the system MUST consider the draft lapsed and draft
again.

#### Scenario: Reviewer replies in waiting thread

- **GIVEN** a waiting PR with `T1:IC_1` and a pending draft
- **WHEN** the reviewer posts `IC_2` as the new last
  comment of `T1`
- **THEN** the stamp changes to `abc|T1:IC_2` and a new
  draft run is eligible

#### Scenario: Owner replies resolves thread

- **GIVEN** a waiting PR with `T1` waiting
- **WHEN** the owner posts in `T1` (last author becomes me)
- **THEN** `T1` no longer waits; the stamp drops `T1` and
  the `review_reply` case closes if no waiting thread
  remains, with no draft

#### Scenario: New thread appears that waits

- **GIVEN** a PR with one waiting `T1:IC_1` and a pending
  draft
- **WHEN** a reviewer opens a new unresolved human thread
  `T2:IC_9` whose last comment is not mine
- **THEN** the stamp grows to include `T2:IC_9` and a new
  draft run is eligible

### Requirement: Rate-limited thread read leaves stamp alone

dispatch-review-replies-FR-005

If the model refresh cannot read thread comments due to a
rate limit or other fetch error, the system MUST NOT change
the stamp or start a new draft; that path is owned by #998.

#### Scenario: Thread comments rate-limited

- **GIVEN** a waiting PR with stamp `abc|T1:IC_1`
- **WHEN** the next refresh fails in `readThreadComments`
  with a rate-limit error
- **THEN** the stamp is left as before and no new draft is
  started

## MODIFIED Requirements

None. No prior capability defined this behavior.

## REMOVED Requirements

None. No prior requirement is removed.
