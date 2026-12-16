# Design

## Context

Both save paths stage leftover work for a `wip/` commit while
excluding Dewey-owned paths, and both do it today with an
`:(exclude)` pathspec:

- `overlaySaveScript` (`internal/dispatch/overlay_actions.go:263`)
  stages into a **scratch index** (`GIT_INDEX_FILE="$tmp/index"`
  copied from the real one) so nothing moves until the push, then
  `git commit-tree` builds the save commit. Its `&&` chain turns a
  failed `git add` into `commit failed`, exit 1, nothing changed.
- `backupScript` (`internal/dispatch/upkeep_backup.go:218`) stages
  into the checkout's **real index** on a freshly created `wip`
  branch, then commits only if `git diff --cached --quiet` reports
  staged work. It never checks `git add`'s exit status.

The failure (#298): `git add -A -- . ':(exclude).uf/dewey/cache/'`
exits 1 with `The following paths are ignored ...` when an excluded
pathspec names a path that exists and is gitignored — everything
else still staged. Verified on git 2.56.1 locally and documented on
2.53.0 in the fleet, with tracked cache files present or not; the
`:!`, glob, and `--ignore-errors` variants fail the same way. The
overlay save's checked status makes it fail every pass; the checkout
backup ignores the status and "gets through by accident" (a
*genuinely* failed staging there would silently push a partial or
empty backup).

These are shell fragments the dispatcher builds as Go strings and
runs on every machine in the fleet, whose git versions vary — the
construct must not depend on one git version's pathspec behavior.

## Goals / Non-Goals

**Goals:**

- Staging succeeds whether an excluded path is ignored, tracked,
  or absent.
- Exclusion semantics are otherwise unchanged: same paths per
  site, untracked excluded paths byte-for-byte untouched on
  disk, tracked excluded churn never saved (the pre-existing
  put-back still restores it, as it does every tracked file),
  same saved content.
- Failure honesty: only a *genuine* staging failure fails an
  operation, and it changes nothing (overlay save) / is undone and
  reported (checkout backup).
- The exclusion holds by construction, not by `git reset`'s good
  behavior: staged residue of an excluded path fails the
  operation.
- Both call sites use one construct, defined once, so they cannot
  drift.

**Non-Goals:**

- Changing which paths each site excludes (the checkout backup
  still excludes only learnings and the cache; adding the reindex
  pid there would be a behavior change nobody asked for).
- Any change past staging: push, PR, reset, `git clean -e`
  exclusions, the learnings PR's `--pathspec-from-file` staging,
  `churnGrep` dirty counting.
- Waiting for or working around a git-side fix for `:(exclude)` +
  ignored paths; the construct must work on the fleet's current
  gits.

## Decisions

### D1: Stage everything, then unstage the excluded paths

Replace the `:(exclude)` pathspec with `git add -A -- .` followed
by `git reset -q -- <excluded paths>` in whichever index the
caller selected. `git add -A` has no excludes to trip over, and
the reset drops the excluded paths whether they were staged
(tracked churn, untracked-but-not-ignored) or never staged
(ignored) — verified locally: the resulting tree equals HEAD for
every excluded path and carries all other work.

Alternatives rejected: `:(exclude)`/`:!`/glob forms (all fail, per
#298), `--ignore-errors` (same failure, per #298), `git add
--force` (would stage the ignored cache — the opposite of the
exclusion), and `git rm -r --cached --ignore-unmatch` (equivalent
effect with cleaner no-match semantics, but the reset form matches
the issue's field-tested snippet and is the more familiar unstage
primitive).

### D2: Guarded chaining — add failure is fatal, unstage residue is
fatal, unstage noise is tolerated

The issue's sketch chains with a semicolon
(`... 2>/dev/null; t=$(git write-tree)`), which silently drops
`git add`'s failure: a genuinely failed staging (unreadable file,
index lock) still produces a commit of the stale index — the save
would push a branch missing the work, the exact loss the save
exists to prevent. Verified: with an unreadable file, the
semicolon form exits 0 and commits an empty tree; the guarded form
below exits nonzero and fires `commit failed`.

Tolerating the unstage step's benign noise cannot mean tolerating
its residue. `git reset` is the exclusion's only actor: if it
fails non-benignly (I/O error, index lock, disk full), the
excluded paths stay staged and would be committed — the exclusion
violation FR-002 forbids, reported as success. The construct
therefore verifies the exclusion instead of assuming it:

```sh
git add -A -- . &&
{ git reset -q -- <paths> 2>/dev/null || :; } &&
{ l=$(git diff --cached --name-only -- <paths>) &&
  [ -z "$l" ] ||
  { echo 'excluded paths remain staged' >&2; false; }; }
```

- `&&` after `git add -A -- .`: a genuine add failure fails the
  operation.
- `{ ... 2>/dev/null || :; }`: the reset's status is neutralized
  and its stderr suppressed, so a benign unstage can never fail or
  pollute output. (`git reset` is observed to be lenient about
  unmatched pathspecs — exit 0 even for absent paths — but the
  wrapper makes the code independent of that leniency across the
  fleet's git versions; only the one tolerated command's stderr
  is redirected, keeping error output honest elsewhere.)
- The final group makes the exclusion hold by construction: after
  the tolerated reset, `git diff --cached --name-only` over the
  excluded paths must list nothing. A non-benign reset failure
  leaves residue; the check catches it, prints a diagnostic, and
  fails the operation. A failed diff command also fails the check
  (the `$(...)` assignment propagates its status), so the
  verification cannot false-pass. Verified on git 2.56.1: the
  check fires when a path remains staged, and the construct
  succeeds with an ignored cache, tracked cache churn (the index
  restored to HEAD for the excluded paths), and no excluded path
  present.

Each site keeps its existing failure contract after the
construct:

- **Overlay save**: `c=$(export GIT_INDEX_FILE=... &&
  <construct> && t=$(git write-tree) && git commit-tree ...) ||
  { echo 'commit failed' >&2; exit 1; }` — unchanged message and
  nothing-changed guarantee; the construct's diagnostic line and
  exit reach the upkeep result through the same channels git's own
  error text already uses.
- **Checkout backup**: the previously ignored `git add` status now
  follows the script's error convention — capture stderr, `undo`,
  print `BK err add: ...`, exit — so neither a partial staging nor
  an exclusion violation can be pushed as a backup.

### D3: One Go helper defines the construct

Both script templates call a small helper (in `internal/dispatch`,
e.g. `stageAllBut(paths ...string) string`) returning the D2
fragment with the given paths, built from the existing
`learningsDir`, `deweyCacheDir`, and `reindexPidPath` constants.
The overlay save passes all three; the checkout backup passes
learnings and cache, as today. The helper MUST shell-quote each
path with the file's existing quoting helpers (`q()` /
`shellQuote`) when interpolating it into the fragment — the same
convention the surrounding templates already use for every other
interpolated value. The paths are package constants today, but
"the current value is safe" is not an input-validation boundary
(Constitution V): quoting is structural, so a future constant
change cannot inject shell syntax into a fragment executed on
every fleet machine. Inlining the fragment twice was rejected: it
is exactly the drift the issue asks to prevent.

### D4: The unstage runs against each site's own index

In the overlay save the reset and the exclusion check run inside
the `GIT_INDEX_FILE` export, so they act on the scratch index; in
the checkout backup they run with no export, so they act on the
real index on the `wip` branch. The helper only emits the
fragment; the caller's environment selects the index, as the
scratch-index design already does for `git add` and `write-tree`.

### D5: Tests mirror the two git realities, not the fixture average

`overlaysTest` tracks the cache (its upstream commits
`.uf/dewey/cache/idx`), which is why the bug never showed in
`TestOverlaySave`. The regression tests build the ignored reality:

- **Overlay save** (`overlay_actions_test.go`): a standalone
  upstream whose commit includes a `.gitignore` covering
  `.uf/dewey/cache/` (so the ignore rule is not itself work),
  cloned as an overlay under a temp ghws root, with an untracked
  cache file plus real work. Fails on the current code with the
  documented `commit failed`; after the fix asserts the save
  outcome (pushed `wip/` branch content, draft PR, overlay back on
  its default branch) and that the cache and any learning stay on
  disk, unsaved.
- **Checkout backup** (`upkeep_backup_test.go`): `forkTest` +
  `leaveWork` plus the ignore rule and a cache file — guards the
  construct swap against regressing backups.
- **Staging-failure scenarios**: driven by an unreadable file
  (`chmod 0`) in the work — the operational definition is the
  stage-all step exiting nonzero, and the test simulates one
  instance of that exit condition — skipped when the test runs as
  root (`os.Geteuid() == 0`, where 0-mode files stay readable).
  Both sites are covered: the overlay save reports and changes
  nothing, and the checkout backup reports `BK err`, runs `undo`,
  and pushes nothing.

A standalone test over extending `overlaysTest`: the shared
fixture's exact counts (`TestWorkspacesOverlayRows`' 7 rows,
`TestSyncAllOverlays`' exact did/left sets) would churn for a bug
they don't cover.

## Risks / Trade-offs

- [Git version variance across the fleet] → Only `git add -A -- .`
  (no excludes, long-stable semantics) can fail the chain before
  the reset; the reset's status is neutralized and the exclusion
  check tolerates no residue, so version differences in either
  cannot fail a save that should succeed or pass one that should
  fail.
- [Reset leniency is an observed, not documented, behavior] → The
  `|| :` wrapper and the residue check mean correctness never
  depends on it: benign noise is tolerated, residue is fatal.
- [Checkout backup now errors where it silently proceeded] →
  Deliberate. `BK err` is an existing machine-parsed channel and
  upkeep failures already alert; the previous silence could push a
  partial backup of work that must never be lost.
- [chmod-0 staging-failure tests are environment-sensitive] →
  Skipped as root; on CI as a normal user they are deterministic.

## Migration Plan

Deploy the fixed `gh-hud` the normal fleet way; both scripts are
generated by the dispatcher, so every machine's own gh-hud (and the
hub's) needs the new binary for its sweeps and save actions to pick
it up. No data migration: the construct changes only script text.
Rollback is the previous binary — the old failure mode returns on
ignored-cache overlays but nothing is corrupted. After deploy, the
six stuck fullsend-ai overlays (cats, enceladus, io, triton,
cuckoo, poplar) un-stick via their normal save paths (upkeep's
overlay backup or the manual action).
