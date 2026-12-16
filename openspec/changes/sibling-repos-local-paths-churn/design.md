# Design

## Context

Current churn filtering lives in
`internal/dispatch/learnings.go` as a
`churnGrep` shell fragment, a `cacheChurn`
helper, and a `dirtyLines` Go function. They
exclude untracked learnings, Dewey's cache,
and the reindex pid file from dirty counts.
`restoreCacheScript` restores the cache churn
in preflight (`dispatch.go:preflight`) and in
the overlay sweep
(`upkeep_overlays.go:overlaysScript`), and a
similar restore appears in `upkeep.go`.

Sibling discovery (uf's machine-local edit to
`.uf/sibling-repos.yaml`) is not covered.
The committed file carries an empty
`siblings: []` list; sibling discovery appends
machine-local sibling entries (including
Linux `local_paths` lines) to the working
tree. That tracked-file diff is not churn
today, so
`inspectScript` (`finish.go`), `preflight`'s
dirty check, and the overlay sweep all count
it as work.

See `proposal.md` for the full motivation and
impact, and
`specs/dispatch-churn-filter/spec.md` for the
behavioral contract.

## Goals / Non-Goals

**Goals:**

- Exclude `.uf/sibling-repos.yaml` from
  leftover/work counts only when its diff is
  purely added `local_paths` lines.
- Restore that file in preflight and in the
  overlay sweep under the same narrow rule,
  next to the existing `restoreCacheScript`
  restores.
- Leave real edits counted as work in all
  paths (inspection, preflight, overlay sweep,
  upkeep).

**Non-Goals:**

- Changing the `.uf/sibling-repos.yaml`
  schema, sibling discovery logic, or how
  `local_paths` is populated.
- Broadly ignoring the file or adding it to
  `.gitignore`.
- Touching the Dewey cache/learnlearnings
  churn behavior.
- Fixing overlay save clearing (#298) — out of
  scope.

## Decisions

### Decision 1: Narrow predicate over file-level ignore

**Choice**: Introduce a predicate
`siblingChurn` that returns true only when
`.uf/sibling-repos.yaml`'s diff is purely
added `local_paths` lines.

**Rationale**: The file is tracked, so a
blanket ignore would silently discard real
edits (new siblings, URL changes). A narrow
rule keeps the safety net while fixing the
recurring false positive that has hit 5 runs
this week.

**Alternatives considered**:

- File-level ignore (add to `churnGrep` or
  `dirtyLines` unconditionally): rejected —
  too broad for a tracked file; would hide
  real work.
- Teach uf to not write `local_paths` on
  Linux: rejected — out of scope for gh-hud
  and would require a cross-repo change in uf.
- Add `.uf/sibling-repos.yaml` to
  `.gitignore`: rejected — the file is
  committed and should stay so.

### Decision 2: Predicate evaluated from `git diff` content

**Choice**: The predicate inspects the
file's `git diff HEAD` output (staged and
unstaged changes together — the same
change `git status --porcelain` reports
for the tracked file): it is churn iff
every changed line is an added `local_paths`
entry (a `-` list item under a `local_paths`
key, allowing whitespace and `-` variations,
whose scalar matches the normative grammar
in DCF-FR-004 — plain, single-quoted, or
double-quoted forms with fixed charset,
escape, and 4096-character bounds, tolerant
of CRLF). Hunk headers and
context lines are diff metadata: only the
added (`+`) and removed (`-`) lines are
evaluated. Attribution to a `local_paths`
block follows the normative algorithm in
DCF-FR-004 (an upward pre-image walk — hunk
context/removed lines, then committed HEAD
content — terminating at the first mapping
key at or below the added line's
indentation, succeeding only for
`local_paths`); when attribution cannot be
established, or when
the diff cannot be obtained, the predicate
returns false (fail closed: ambiguity and
failure are never churn). The diff output is
untrusted, data-only input: no `eval`, no
interpolation of diff content into shell
commands, fixed-path git invocations. Any
removed line or any added line outside that
pattern makes it non-churn.

**Rationale**: `git status --porcelain`
alone cannot distinguish the diff shape of a
tracked file. `git diff` provides the needed
signal without altering the existing
`churnGrep` shell path. The rule mirrors the
issue's requested narrow definition and keeps
the file counted when the diff is anything
else.

**Alternatives considered**:

- Status-only heuristic (e.g., check
  `M` vs `??`): rejected — insufficient to
  distinguish local-paths-only from real
  edits.
- Parse the YAML and compare paths:
  rejected — heavier, couples to YAML shape,
  and still needs diff awareness for
  removals.

### Decision 3: Restore helper alongside `restoreCacheScript`

**Choice**: Add `restoreSiblingScript(gitC
string) string` that restores only
`.uf/sibling-repos.yaml` when the predicate
holds, and invoke it next to every existing
`restoreCacheScript` call (preflight and
overlay sweep).

**Rationale**: Mirrors the established
pattern for Dewey's cache churn: restore
before counting. Keeps each call site's
structure familiar and makes the new behavior
discoverable by searching for the sibling
restore helper.

**Alternatives considered**:

- Inline shell without a helper: rejected —
  duplicates logic across 3+ call sites and
  diverges from the existing cache pattern.
- Single combined helper that restores both:
  rejected — mixes two independent churn
  concerns; the cache restore has its own
  lifecycle (#156) and should stay separate.

### Decision 4: Keep `churnGrep` for untracked/cache, extend `dirtyLines` for sibling

**Choice**: Leave `churnGrep` (shell) and
`cacheChurn` (Go) for their current
untracked/cache cases. Extend `dirtyLines` to
also drop the sibling file when the predicate
says it is churn.

**Rationale**: `churnGrep` and `cacheChurn`
already have tests and call-site
expectations. Extending `dirtyLines` keeps
the Go-side counting correct while the shell
paths gain a restore step that makes the
count moot. Both layers stay consistent.

**Alternatives considered**:

- Extend `churnGrep` with a sibling pattern:
  rejected — `churnGrep` is a status-line
  filter and cannot express "diff is purely
  added local_paths" without extra shell
  logic that would be fragile to maintain.

### Decision 5: Shell and Go restore paths both covered

**Choice**: The shell scripts
(`inspectScript`, `overlaySyncScript`,
`overlaysScript`, `upkeepScript`) gain a
sibling restore step; the Go preflight gains
a `siblingChurn`-aware restore before its
`dirtyLines` check.

**Rationale**: The issue names both the
inspection (finish) and the overlay sweep
(shell) as affected, and preflight is the
other refusal point. Covering both layers
ensures no path reintroduces the false
positive.

### Decision 6: Provenance for every restore outcome

**Choice**: Every path that restores sibling
churn — and every path whose restore fails
or whose verification fails so the restore
never runs — emits a deterministic
provenance record (DCF-FR-006): successes
name the restore, the operating root, and
the predicate outcome; failures name the
path, the failed step (verification,
restore, or re-verification), and the
reason, on the same channel.

**Rationale**: Without failure provenance,
"no churn existed" and "churn restore
failed silently" are indistinguishable in
the logs, and the count-as-work semantics of
DCF-FR-002/003 lose their diagnostic value.
Every outcome leaving a trace makes the
fail-closed behavior operator-visible.

**Alternatives considered**:

- Log only successes: rejected — the
  failure path is the one operators debug;
  a work-count line without a reason hides
  the cause.
- Route failures to a separate error
  channel: rejected — a second channel
  invites format drift between the Go and
  shell paths; one channel keeps the
  record deterministic.

### Decision 7: Verify-restore-verify path safety

**Choice**: Before the predicate or
restore, the operating root is verified by
symlink-resolving canonicalization of
`<root>/.uf/sibling-repos.yaml` (must equal
the fixed path, must be a regular file);
the restore is a fixed relative-path
`git checkout HEAD --` inside the verified
root; and after the restore the same
verification runs again (DCF-FR-007).

**Rationale**: The restore is the one
state-changing act in this feature.
Verifying only before it leaves a TOCTOU
window in which a substituted symlink
redirects the checkout; re-verifying after
the restore detects substitution instead of
trusting it. `checkout HEAD --` also
guarantees the restore clears exactly what
the predicate judged — index and worktree
against HEAD, the same change
`git status --porcelain` reports.

**Alternatives considered**:

- Single-check verify-then-restore:
  rejected — two separate commands leave
  the gap this decision closes.
- Restoring by a resolved absolute path:
  rejected — the resolved path is
  adversary-influenced state; only the
  fixed relative path inside the verified
  root is safe (DCF-FR-008).

## Risks / Trade-offs

- **False negative (churn not recognized)**:
  If the predicate is too strict (e.g.,
  whitespace or quoting variations), some
  churn could still count as work →
  Mitigation: define the predicate with
  permissive whitespace handling and add
  parameterized tests covering observed diffs
  from the 5 flagged runs.

- **False positive (real edit suppressed)**:
  If the predicate is too loose, a real edit
  could be silently discarded → Mitigation:
  predicate returns false on any removed line
  or any added non-`local_paths` line; restore
  only when predicate is true; existing tests
  for real-edit counting remain green.

- **Shell/`git diff` availability in remote
  machines**: `git diff` must be available
  where preflight/sweep run (it is — all
  sites already run git commands) →
  Mitigation: predicate gracefully returns
  false (treat as work) when diff output
  cannot be obtained.

- **Regression to existing churn behavior**:
  Extending `dirtyLines` or adding shell
  steps could disturb Dewey churn handling →
  Mitigation: no change to `churnGrep`,
  `cacheChurn`, or `restoreCacheScript`;
  targeted tests assert both churn types are
  still excluded.

- **Out-of-scope restore via a symlinked
  file**: a `.uf/sibling-repos.yaml` that is
  a symlink (or resolves outside the
  repository/overlay root) would make
  `git checkout` act outside the intended
  scope, amplified by the sweep across
  overlays → Mitigation: a path-safety guard
  (DCF-FR-007) verifies the file via
  symlink-resolving canonicalization
  (`realpath -e` / `filepath.EvalSymlinks`)
  against the operating root, treats every
  resolution or stat failure as work, and
  restores through a fixed relative-path
  `git checkout HEAD --` inside the
  verified root, re-verifies after the
  restore, and counts the file as work on
  any failure.

## Migration Plan

1. Merge this change to `main` and deploy
   gh-hud to hub and workers.
2. The next overlay sweep and next preflight
   will restore the stale
   `.uf/sibling-repos.yaml` churn in the 4
   affected overlays and in any checkout that
   carries it.
3. Subsequent runs on Linux machines will no
   longer be marked left-work for this diff
   alone.
4. No manual cleanup is required; the restore
   is idempotent. If a real edit was
   incorrectly restored, it can be re-applied
   from the stash or from `git diff HEAD`
   before the sweep.

**Rollback**: Revert the commits. The
predicate and restore are additive; reverting
returns to the prior behavior (Linux churn
again counted as work) with no data loss
beyond the re-introduced false positives.
Real edits remain intact because they were
never restored.

## Open Questions

(none — the narrow predicate definition and
restore placement are fully specified above
and do not require deferred decisions)
