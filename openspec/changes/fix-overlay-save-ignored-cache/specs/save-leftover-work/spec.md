# Spec Delta

## Requirement Numbering

This change allocates save-leftover-work-FR-001 through
save-leftover-work-FR-004 for its four added requirements. The
range save-leftover-work-FR-005 through save-leftover-work-FR-010
is reserved for future changes of the save-leftover-work
capability. No sibling capabilities exist yet: openspec/specs/
is empty and this change establishes the first capability.

## Purpose

Saving a repo's leftover work to a wip branch — the overlay save
action (which upkeep's overlay leftovers backup runs too) and
upkeep's checkout leftovers backup — stages every change while
excluding Dewey-owned paths, and must never fail on an ignore
rule or lose work.

## ADDED Requirements

### Requirement: Saving tolerates ignore rules on excluded paths

save-leftover-work-FR-001

The overlay save and upkeep's checkout leftovers backup MUST
stage every change for their wip commit even when an excluded
path exists and is gitignored, and MUST NOT report failure for
that reason alone.

#### Scenario: Overlay save with an ignored Dewey cache

- **GIVEN** an overlay whose repo ignores `.uf/dewey/cache/`,
  with a cache file present and other uncommitted work
- **WHEN** the overlay save runs
- **THEN** it pushes the work to its wip branch, opens the draft
  PR, and puts the overlay back on its default branch, reporting
  no failure

#### Scenario: Checkout backup with an ignored Dewey cache

- **GIVEN** a checkout with leftovers to back up whose repo
  ignores `.uf/dewey/cache/`, with a cache file present
- **WHEN** upkeep backs the leftovers up
- **THEN** the backup lands on the fork's wip branch with the
  work, reporting no failure

### Requirement: Excluded paths are never saved

save-leftover-work-FR-002

The overlay save MUST NOT save untracked learnings
(`.uf/dewey/learnings/`), Dewey's cache (`.uf/dewey/cache/`), or
the reindex pid file (`.uf/dewey/gh-hud-reindex.pid`). Upkeep's
checkout leftovers backup MUST NOT save untracked learnings or
Dewey's cache. Both MUST leave every excluded path on disk,
whether the paths are ignored, tracked, or absent. Untracked
excluded paths MUST remain byte-for-byte untouched. Tracked
excluded files end at their committed baseline, like every
other tracked file, when the operation restores the checkout;
the exclusion's own guarantee is that their churn is never
saved. The exclusion MUST hold even when the unstage step
fails: if any excluded path is still staged after the unstage
step, the operation MUST treat that as a staging failure under
FR-003 or FR-004 and abort rather than save it.

#### Scenario: Exclusions alongside real work

- **GIVEN** an overlay with uncommitted work plus an untracked
  learning, tracked cache churn, and a reindex pid file
- **WHEN** the overlay save runs
- **THEN** the wip branch carries the work and none of the
  excluded paths' changes (tracked paths keep their committed
  baseline), and all three remain on disk: the learning and pid
  byte-for-byte as they were, the tracked cache file back at its
  committed baseline (the save's put-back restores every tracked
  file)

#### Scenario: No excluded path present

- **GIVEN** an overlay with uncommitted work and no learning,
  cache, or pid file anywhere in it
- **WHEN** the overlay save runs
- **THEN** it succeeds, tolerating that the unstage step
  matched no paths

#### Scenario: Unstage step fails non-benignly

- **GIVEN** an overlay with uncommitted work whose unstage step
  cannot complete (for example an index or I/O error), leaving
  an excluded path staged
- **WHEN** the overlay save runs
- **THEN** it reports its staging failure and changes nothing:
  nothing is pushed and no excluded path leaves the workspace

### Requirement: Overlay save aborts on a staging failure

save-leftover-work-FR-003

Staging failure is defined operationally: either the save's
stage-all step (`git add -A -- .`) exits nonzero, or an excluded
path remains staged after the unstage step. When staging fails,
the overlay save MUST report the failure (with captured stderr
where available), change nothing — branch, working tree, and
index stay as they were — and exit nonzero.

#### Scenario: Staging fails mid-save

- **GIVEN** an overlay with uncommitted work whose stage-all
  step exits nonzero (for example because staging cannot read an
  unreadable file)
- **WHEN** the overlay save runs
- **THEN** it reports its staging failure and the overlay is
  exactly as it was: nothing pushed and no branch moved

### Requirement: Checkout backup aborts on a staging failure

save-leftover-work-FR-004

Staging failure is defined operationally: either the backup's
stage-all step (`git add -A -- .`) exits nonzero, or an excluded
path remains staged after the unstage step. When staging fails,
upkeep's checkout leftovers backup MUST undo the branch switch,
report the failure (with captured stderr where available), and
push nothing, rather than commit whatever happened to be staged.

#### Scenario: Staging fails mid-backup

- **GIVEN** a checkout whose leftovers staging cannot read (for
  example an unreadable file)
- **WHEN** upkeep backs the leftovers up
- **THEN** it reports the failure, the checkout is back on its
  branch with its work, and nothing was pushed to the fork

## MODIFIED Requirements

None. This change establishes the save-leftover-work capability;
there is no existing requirement to modify.

## REMOVED Requirements

None. No existing requirement is removed.
