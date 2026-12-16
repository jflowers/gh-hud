# Proposal

## Why

An overlay's "Save Work to a Draft PR" action — the escape hatch
that commits an overlay's leftover work to a `wip/` branch, opens a
draft PR, and resets the overlay — fails every pass with
`commit failed` whenever the overlay ignores `.uf/dewey/cache`
(issue #298). `overlaySaveScript`
(`internal/dispatch/overlay_actions.go:263`) stages the save with
`git add -A -- . ':(exclude).uf/dewey/learnings/'
':(exclude).uf/dewey/cache/' ':(exclude).uf/dewey/gh-hud-reindex.pid'`,
and git (2.53.0) exits 1 when an `:(exclude)` pathspec names a
path that exists and is gitignored — even though
everything else staged — so the `&&` chain reports
`commit failed` and the overlay stays dirty. Dispatch refuses a
workspace whose overlay holds work, so 6 of 9 fullsend-ai instance
workspaces (cats, enceladus, io, triton, cuckoo, poplar) are stuck
taking no work. The issue documents that the failure reproduces
whether the cache is tracked or not, and that the `:!`, glob, and
`--ignore-errors` variants fail the same way.

The checkout leftovers backup (`backupScript`,
`internal/dispatch/upkeep_backup.go:218`) uses the same
`:(exclude)` pathspec but never checks `git add`'s exit status, so
it gets through by accident today — and a genuinely failed staging
(index lock, permissions) would silently commit and push a partial
or empty backup of work that must never be lost.

## What Changes

- **Stage, then unstage, then verify** — both scripts stage
  everything (`git add -A -- .`), drop the excluded paths from the
  index (`git reset -q -- <excluded paths>`), and verify that no
  excluded path remains staged (`git diff --cached --name-only`
  over the paths must list nothing), which works whether the
  excluded paths are ignored, tracked, or absent. The unstage
  step's benign noise (a pathspec matching nothing) is tolerated
  with its stderr suppressed; a genuine `git add -A` failure or an
  excluded-path residue still fails the operation, so the
  exclusion holds by construction rather than by `git reset`'s
  good behavior.
- **`overlaySaveScript`** (`internal/dispatch/overlay_actions.go`):
  the scratch-index staging keeps its current failure contract — a
  staging failure prints `commit failed`, changes nothing, and
  exits 1.
- **`backupScript`** (`internal/dispatch/upkeep_backup.go`): the
  same construct, replacing the silently-ignored `git add`. A
  genuine staging failure now reports `BK err`, runs the existing
  `undo`, and changes nothing — instead of silently backing up
  whatever happened to be staged.
- **Tests**: regression tests in `overlay_actions_test.go`
  (ignored cache, the exclusion set, staging failure) and
  `upkeep_backup_test.go` (ignored cache, staging failure).

Not changing: which paths are excluded at each site (the overlay
save keeps learnings, cache, and the reindex pid; the checkout
backup keeps learnings and cache, as today), the `git clean -e`
exclusions, the learnings PR staging (`--pathspec-from-file`), and
everything downstream of staging (push, PR, reset) — only the
staging construct.

## Capabilities

### New Capabilities

- `save-leftover-work`: Saving a repo's leftover work to a `wip/`
  branch — the overlay save action and upkeep's checkout/overlay
  leftovers backups — must stage every change while excluding
  Dewey-owned paths (untracked learnings, the Dewey cache, the
  reindex pid file), must not fail because an excluded path is
  gitignored, must never save an excluded path (verified, not
  assumed), and must abort without changing anything when staging
  genuinely fails.

### Modified Capabilities

None. `openspec/specs/` is empty; this change establishes the
first capability.

## Impact

- **Code**: `internal/dispatch/overlay_actions.go`
  (`overlaySaveScript`), `internal/dispatch/upkeep_backup.go`
  (`backupScript`). Both are shell-script fragments the dispatcher
  runs on remote machines; no Go API, CLI, or config surface
  changes.
- **Behavior**: the overlay save succeeds again on overlays that
  ignore the cache (unblocking the stuck fullsend-ai workspaces
  once deployed); the checkout backup now reports and undoes a
  genuine staging failure instead of silently proceeding.
- **Tests**: `internal/dispatch/overlay_actions_test.go`,
  `internal/dispatch/upkeep_backup_test.go`.
- **Out of scope**: the git behavior itself (a git-side fix would
  make the old construct work; this change must not depend on
  one), and any change to which paths count as excluded work.

## Constitution Alignment

Assessed against the Unbound Force org constitution
(`.specify/memory/constitution.md`).

### I. Autonomous Collaboration

**Assessment**: PASS

The save action is the fleet's unattended escape hatch for dirty
overlays; when it fails, a human must intervene by hand on every
machine. The fix keeps that loop autonomous: outcomes continue to
flow through the existing self-describing surfaces (the upkeep
result's `Did`/`Left`/`Err` lines, the `BK` lines) with no new
coordination surface.

### II. Composability First

**Assessment**: PASS

No new dependencies, commands, or cross-package coupling. The fix
is a self-contained shell construct applied identically at both
existing call sites, using the path constants (`learningsDir`,
`deweyCacheDir`, `reindexPidPath`) that already define the
exclusion set, defined once in a shared helper so the two sites
cannot drift.

### III. Observable Quality

**Assessment**: PASS

Failure stays observable and honest: `commit failed` / `BK err`
now fire only when staging genuinely failed or an excluded path
remains staged, and the tolerated unstage step (`git reset`)
suppresses only its own stderr so a benign pathspec mismatch
cannot pollute the machine-parsed output. Success lines
(`pushed`/`pr`/`back`/`left`) are unchanged.

### IV. Testability

**Assessment**: PASS

The regression tests drive the real actions against real git repos
built in `t.TempDir()` and assert observable side effects: the
save succeeds, the pushed `wip/` branch contains the work but not
the ignored cache, and the overlay ends clean on its default
branch with the cache untouched. They fail on the current code
(the documented repro). The staging-failure tests simulate the
operational failure definition (the stage-all step exiting
nonzero) with an unreadable file, skipped when the suite runs as
root.

### V. Security by Default

**Assessment**: PASS

No new inputs, privileges, or paths; the staging construct uses
the same in-repo constants, shell-quoted through the existing
quoting helpers, and the save's existing refuse-when-in-use gate
is untouched. Stderr redirection is scoped to the one tolerated
command rather than applied broadly, and the exclusion
verification prevents Dewey-owned paths from being pushed off the
machine even when the unstage step fails.
