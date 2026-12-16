## Why

uf's machine-local sibling discovery appends
machine-local sibling entries (including
Linux `local_paths` lines) to
`.uf/sibling-repos.yaml` on machines where
discovery runs. The committed file carries an
empty `siblings: []` list, so every such run
carries a tracked-file diff that is not the
agent's work. The after-run
inspection counts it as left work, the run gets
`!`, the overlay holds the workspace, and the
same leftover recurs on every affected machine
(5 feedback runs flagged this week, 4 overlays
still affected).

## What Changes

- Extend churn filtering so a change to
  `.uf/sibling-repos.yaml` whose diff is purely
  added `local_paths` lines is treated as churn
  (not work), matching how Dewey's cache is
  handled.
- Restore that file in preflight when its only
  change is the local-paths churn, alongside the
  existing `restoreCacheScript` restore.
- Restore that file in the overlay upkeep sweep
  (next to `restoreCacheScript`) under the same
  narrow rule.
- Keep real edits counted as work: any diff
  beyond purely added `local_paths` lines MUST
  still be surfaced as leftovers and block
  dispatch/preflight as before.
- Fail closed everywhere: unobtainable
  diffs, unattributable added lines, and
  non-regular or symlinked sibling files are
  treated as work, never churn; diff content
  is handled as untrusted, data-only input.

## Capabilities

### New Capabilities

- `dispatch-churn-filter`: Churn exclusion and
  restore for machine-local
  `.uf/sibling-repos.yaml` `local_paths`
  additions.

### Modified Capabilities

- (none — no existing capability specs to
  modify; this change introduces a new
  capability delta)

### Removed Capabilities

- (none)

## Impact

- Affected code: `internal/dispatch/learnings.go`
  (`churnGrep`, `cacheChurn`, `dirtyLines`,
  `restoreCacheScript` and the new sibling
  counterpart), `internal/dispatch/finish.go`
  (`inspectScript`, `overlaySyncScript`),
  `internal/dispatch/dispatch.go` (`preflight`),
  `internal/dispatch/upkeep_overlays.go`
  (`overlaysScript`), `internal/dispatch/upkeep.go`
  (`upkeepScript`), and any other site using
  `churnGrep`/`dirtyLines`.
- Affected systems: after-run inspection
  (finish), preflight, overlay sync, upkeep
  sweep, and `hud_workspaces` overlay display.
- No API or schema changes to
  `.uf/sibling-repos.yaml` itself.
- No new dependencies.
- Documentation: no README/AGENTS.md update
  needed — the churn rule is an internal
  filter; the README's existing Dewey-cache
  churn paragraphs remain the user-facing
  description, and `hud_workspaces` output
  keeps its current shape.
- Post-merge follow-ups (informational, not
  tasks): archive the change via
  `openspec archive sibling-repos-local-paths-churn`;
  confirm the 4 affected overlays (mini2
  `fullsend-ai@enceladus/.uf/agents` and
  `fullsend-ai@triton/.uf/fullsend`, lap2
  `fullsend-ai@cuckoo/.uf/agents`, lap1
  `fullsend-ai@poplar/.uf/agents`) are
  cleared on the next upkeep sweep.

## Constitution Alignment

Assessed against the Unbound Force org
constitution.

### I. Autonomous Collaboration

**Assessment**: PASS

The change preserves artifact-based
collaboration: inspection, preflight, and
upkeep outputs remain self-describing and
consumed without synchronous coupling. The
narrow churn rule is a local filtering
decision that does not alter the Hero
Interface Contract or introduce cross-hero
blocking.

### II. Composability First

**Assessment**: PASS

The change adds no mandatory dependency and
does not alter installability. gh-hud's
standalone value is unchanged; the fix only
prevents a machine-local file from being
misclassified as work. No extension point is
removed.

### III. Observable Quality

**Assessment**: PASS

Quality claims remain machine-parseable: the
inspection and upkeep outputs continue to
report leftovers and did/left counts in their
existing tab-separated formats with provenance
(branch, commit, workspace). The churn rule
is deterministic and testable against
`git diff` output.

### IV. Testability

**Assessment**: PASS

The narrow `local_paths`-only predicate is
unit-testable in isolation from git/network
state via injected diff content and synthetic
`git status --porcelain` lines. Existing
`churnGrep`/`dirtyLines` tests provide the
pattern to extend. Coverage for the new
predicate MUST be defined in the plan and
enforced before implementation.

### V. Security by Default

**Assessment**: PASS

No new external input surface, dependency, or
privilege change. The narrow rule reduces
false positives without suppressing real
edits: any diff beyond purely added
`local_paths` lines is still treated as work
and surfaced, preserving least-surprise and
avoiding silent data loss.
