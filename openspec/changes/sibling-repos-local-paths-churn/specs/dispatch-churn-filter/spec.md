# Capability: dispatch-churn-filter

Requirement allocation: DCF-FR-001 through
DCF-FR-008 allocated to this change. Future
changes of this capability MUST continue from
DCF-FR-009. No sibling capabilities allocate
from this range; sibling requirements live
under their own capability paths.

## ADDED Requirements

### Requirement: Sibling local-paths churn exclusion

ID: DCF-FR-001

The system MUST treat a change to
`.uf/sibling-repos.yaml` as churn (not work)
when and only when its diff is purely added
`local_paths` lines. The inspection,
preflight, overlay sync, and upkeep paths MUST
exclude such a file from leftover/work counts
using the same churn-filtering mechanism that
excludes Dewey's cache.

#### Scenario: Purely added local_paths lines are churn

- **GIVEN** the working tree has a modified
  `.uf/sibling-repos.yaml` whose
  `git diff HEAD` contains only added lines
  matching the
  `local_paths` entry pattern and no other
  added, removed, or modified lines
- **WHEN** the after-run inspection evaluates
  leftovers via `git status --porcelain`
- **THEN** the file MUST NOT appear in the
  leftovers list and the run MUST NOT be
  marked left-work for this file alone

#### Scenario: Mixed diff is still work

- **GIVEN** `.uf/sibling-repos.yaml` has a
  diff that includes any line beyond purely
  added `local_paths` entries (for example, a
  URL change, a removed entry, or a renamed
  field)
- **WHEN** the inspection evaluates leftovers
- **THEN** the file MUST appear as
  uncommitted work and the run MUST be marked
  left-work when no other exception applies

#### Scenario: Untouched sibling file is unaffected

- **GIVEN** `.uf/sibling-repos.yaml` has no
  modification in the working tree
- **WHEN** the inspection evaluates leftovers
- **THEN** the churn rule MUST have no effect
  and the file MUST NOT be introduced into the
  count

### Requirement: Preflight restores sibling churn

ID: DCF-FR-002

During preflight, when the checkout contains a
change to `.uf/sibling-repos.yaml` that
satisfies the churn predicate (purely added
`local_paths` lines), the system MUST restore
that file to its committed state before
checking for dirty work and before attempting
the fast-forward. The restore MUST be placed
alongside the existing Dewey cache restore
(`restoreCacheScript`) and MUST NOT affect
files that do not satisfy the predicate. When
the restore itself fails, the restore-failure
semantics of DCF-FR-007 apply: the file MUST
be counted as work and preflight MUST proceed
as if the file were dirty (refusing or
stashing per the configured dirty policy),
never as clean and never silently.

#### Scenario: Preflight restores churn before dirty check

- **GIVEN** the checkout has only the
  sibling-repos churn file modified and the
  preflight dirty check would otherwise refuse
- **WHEN** preflight runs
- **THEN** it MUST restore
  `.uf/sibling-repos.yaml` first and then
  proceed without refusing for that file

#### Scenario: Preflight preserves real sibling edits

- **GIVEN** the checkout has a real edit to
  `.uf/sibling-repos.yaml` (diff beyond purely
  added `local_paths` lines)
- **WHEN** preflight runs
- **THEN** it MUST NOT restore the file and
  MUST refuse or stash per the configured
  dirty policy as it does for any other dirty
  file

### Requirement: Overlay sweep restores sibling churn

ID: DCF-FR-003

During the overlay upkeep sweep (the periodic
`overlaysScript` pass over `*/.uf/*`
overlays), the system MUST restore
`.uf/sibling-repos.yaml` churn in each overlay
before counting uncommitted files, using the
same narrow predicate as preflight. The
restore step MUST sit next to the existing
`restoreCacheScript` handling for Dewey's
cache. When the restore itself fails, the
restore-failure semantics of DCF-FR-007
apply: the file MUST be counted as
uncommitted, the overlay MUST remain in its
`left` state, and the failure MUST be
surfaced through the sweep's normal
reporting — never as clean and never
silently.

#### Scenario: Overlay sweep clears sibling churn

- **GIVEN** an overlay `fullsend-ai@poplar/.uf/agents`
  has only a sibling-repos churn modification
- **WHEN** the overlay sweep runs
- **THEN** it MUST restore the file in that
  overlay, report the restore as a `did`
  entry, and consider the overlay clean for
  fast-forward eligibility (subject to other
  checks)

#### Scenario: Overlay sweep leaves real edits

- **GIVEN** an overlay has a real edit to
  `.uf/sibling-repos.yaml`
- **WHEN** the sweep evaluates that overlay
- **THEN** it MUST count the file as
  uncommitted and leave the overlay in the
  `left` state with an uncommitted reason

### Requirement: Narrow predicate definition

ID: DCF-FR-004

The churn predicate for
`.uf/sibling-repos.yaml` MUST be narrow,
precise, and fail-closed. The diff source
is `git -C <root> diff HEAD --
.uf/sibling-repos.yaml` — staged and
unstaged changes together, exactly the
change `git status --porcelain` reports
for the tracked file — and the predicate
MUST evaluate only its changed lines: the
added (`+`) and removed (`-`) lines of each
hunk. Hunk headers
(`@@`) and context lines are diff metadata
and MUST NOT affect the result. The file is
churn if and only if every changed line is
an added `local_paths` entry, where an added
`local_paths` entry is a changed line that:

- begins with optional leading whitespace
  followed by a `-` list marker,
- continues with exactly one scalar value
  that matches the normative grammar
  below, with nothing after it except an
  optional trailing CR,
- tolerates CRLF line endings and any
  indentation depth, and
- is attributable to a
  `local_paths` sequence block by the
  normative attribution algorithm below.

The scalar value grammar is normative and
MUST be matched identically by every
implementation (the Go preflight and every
shell path):

- **Plain form**: a non-empty value of at
  most 4096 characters containing no
  control characters (U+0000 through
  U+001F, U+007F, U+0080 through U+009F),
  not beginning with any of `'`, `"`, `&`,
  `*`, `!`, `%`, `@`, `` ` ``, `{`, `[`,
  `|`, `>`, or `#`, not beginning with
  `-`, `?`, or `:` followed by a space,
  not containing the sequence `: ` (colon
  followed by space), and not ending
  with `:`.
- **Single-quoted form**: `'` enclosing a
  non-empty value of at most 4096
  characters with no control characters,
  where the only recognized escape is
  `''` (a literal single quote).
- **Double-quoted form**: `"` enclosing a
  non-empty value of at most 4096
  characters with no control characters,
  where the only recognized escapes are
  `\"` and `\\`.
- YAML anchors (`&name`), aliases
  (`*name`), tags (`!tag` or `!!tag`),
  merge keys (`<<`), and flow collections
  (`[...]` or `{...}`) are not scalar
  values under this grammar: a changed
  line carrying any of them makes the
  file not churn.

A scalar that fails this grammar — empty,
overlong, control-bearing, or any other
shape — makes the file not churn (fail
closed).

The attribution algorithm is normative and
MUST be implemented identically by every
path (the Go preflight and every shell
path):

1. For each added entry line, walk upward
   through the pre-image view — the
   context and removed lines above it in
   the same hunk, in reverse order, then
   the committed (HEAD) content above the
   pre-image position the hunk header
   indicates (with `git diff HEAD`, the
   pre-image is the committed content).
   Added lines do not exist in the
   pre-image and are never part of the
   walk.
2. During the walk, skip blank lines,
   comment lines (first non-space
   character `#`), and list-item lines
   that carry no key.
3. Terminate at the first mapping-key line
   at an indentation no greater than the
   added line's. A mapping-key line is a
   line that after optional indentation,
   and optionally after a `- ` list
   marker, has a `:` at the end of the
   line or followed by a space; the
   trimmed text before that colon is the
   key. The indentation is measured at
   the first non-space column (the `-`
   marker's, when present). List items
   without a key do not terminate the
   walk.
4. Attribution succeeds if and only if the
   terminating key is exactly
   `local_paths` with nothing after it on
   the same line except optional
   whitespace or a trailing comment — its
   value is the block below. Any other
   terminating key, a `local_paths` key
   with a same-line value (quoted or
   flow), terminating by reaching the
   start of the file, or needing committed
   (HEAD) content that cannot be obtained,
   fails attribution (fail closed).

Any removed line, any added line outside
that pattern (including `name`, `url`,
`role`, or other key changes, and `-` items
attributable to a different key), and any
added line whose attribution to a
`local_paths` block cannot be established
MUST cause the predicate to return false.
When the diff for the file cannot be
obtained (git missing, command failure,
permission denied, corrupted repository),
the predicate MUST return false and no
restore runs in any path: the file is then
counted as work. Ambiguity is never churn.

#### Scenario: Removed local_paths line is not churn

- **GIVEN** the diff for
  `.uf/sibling-repos.yaml` contains a removed
  `local_paths` entry
- **WHEN** the predicate is evaluated
- **THEN** it MUST return false and the file
  MUST be treated as work

#### Scenario: Added non-local_paths line is not churn

- **GIVEN** the diff contains an added line
  such as a new sibling `name` or `url`
- **WHEN** the predicate is evaluated
- **THEN** it MUST return false

#### Scenario: Quoted local_paths entry is churn

- **GIVEN** the diff contains only added
  `local_paths` entries whose scalar values
  are single-quoted or double-quoted
- **WHEN** the predicate is evaluated
- **THEN** it MUST return true

#### Scenario: CRLF diff lines evaluate like LF

- **GIVEN** the diff's changed lines carry
  CRLF line endings
- **WHEN** the predicate is evaluated
- **THEN** the result MUST be identical to
  the same diff with LF line endings

#### Scenario: Escaped quote in a quoted scalar is churn

- **GIVEN** the diff contains only added
  `local_paths` entries whose quoted
  values use the recognized escapes
  (single-quoted `'it''s'` or
  double-quoted `"a\"b"`)
- **WHEN** the predicate is evaluated
- **THEN** it MUST return true

#### Scenario: Empty scalar value is not churn

- **GIVEN** the diff contains an added `-`
  list item with no scalar value, or with
  an empty quoted value (`''` or `""`)
- **WHEN** the predicate is evaluated
- **THEN** it MUST return false (fail
  closed)

#### Scenario: Control character in a scalar is not churn

- **GIVEN** the diff contains an added
  `local_paths` entry whose scalar value
  contains a control character (for
  example a byte below 0x20 or the
  delete character 0x7F)
- **WHEN** the predicate is evaluated
- **THEN** it MUST return false (fail
  closed)

#### Scenario: Overlong scalar value is not churn

- **GIVEN** the diff contains an added
  `local_paths` entry whose scalar value
  is longer than 4096 characters
- **WHEN** the predicate is evaluated
- **THEN** it MUST return false (fail
  closed)

#### Scenario: Anchor, alias, tag, or flow collection is not churn

- **GIVEN** the diff contains an added `-`
  item carrying a YAML anchor (`&name`),
  alias (`*name`), tag (`!tag`), merge
  key (`<<`), or flow collection
  (`[...]` or `{...}`)
- **WHEN** the predicate is evaluated
- **THEN** it MUST return false

#### Scenario: Added list item under a different key is not churn

- **GIVEN** the diff contains an added `-`
  item attributable to a key other than
  `local_paths`
- **WHEN** the predicate is evaluated
- **THEN** it MUST return false

#### Scenario: Unattributable added item is not churn

- **GIVEN** the diff contains an added `-`
  item whose enclosing sequence block the
  attribution algorithm cannot establish
  (the walk terminates at another key or
  at the file start)
- **WHEN** the predicate is evaluated
- **THEN** it MUST return false (fail
  closed)

#### Scenario: Unobtainable diff is work, never churn

- **GIVEN** `git diff HEAD` for
  `.uf/sibling-repos.yaml` cannot be
  obtained (git missing, command failure,
  permission denied, corrupted repository)
- **WHEN** the predicate is evaluated in any
  path
- **THEN** it MUST return false, the file
  MUST be counted as work, and no restore
  MUST run

### Requirement: Existing churn behaviors unchanged

ID: DCF-FR-005

The existing churn exclusions MUST remain
unchanged: untracked learnings under
`.uf/dewey/learnings/`, any change under
`.uf/dewey/cache/` (restored via
`restoreCacheScript`), and the reindex pid
file `.uf/dewey/gh-hud-reindex.pid`. The new
sibling-repos rule MUST NOT alter their
filtering, restore timing, or counting.

#### Scenario: Dewey churn still excluded

- **GIVEN** the working tree has both a Dewey
  cache change and a sibling-repos churn
  change
- **WHEN** dirty counting runs
- **THEN** both files MUST be excluded from
  the count

### Requirement: Observability of sibling churn handling

ID: DCF-FR-006

Every path that restores
`.uf/sibling-repos.yaml` churn MUST leave a
runtime provenance record, and so MUST
every path whose restore fails or whose
verification fails so the restore never
runs: no restore outcome is silent. A
successful restore's record names the
sibling restore, the operating root, and
the predicate outcome. A failed restore's
record is a deterministic line on the same
channel naming the path, the failed step
(verification, restore, or
re-verification), and the failure reason.
The overlay sweep MUST emit a `did` entry
that names the overlay and the action in
the same form as the existing Dewey cache
restore. Preflight and inspection MUST each
emit a deterministic log line in the same
form as their existing logging, retained in
the step's normal output. Tests MUST assert
the record in every path, for success and
failure alike.

#### Scenario: Sweep reports sibling restore

- **GIVEN** the sweep restores sibling churn
  in an overlay
- **WHEN** the sweep output is parsed
- **THEN** the pass result MUST contain a
  `did` entry for that overlay describing the
  sibling restore

#### Scenario: Preflight logs the sibling restore

- **GIVEN** preflight restores sibling churn
  in a checkout
- **WHEN** the preflight output is parsed
- **THEN** it MUST contain a log line naming
  the sibling restore, the operating root,
  and the predicate outcome

#### Scenario: Inspection logs the sibling restore

- **GIVEN** the after-run inspection restores
  sibling churn in a checkout
- **WHEN** the inspection output is parsed
- **THEN** it MUST contain a log line naming
  the sibling restore, the operating root,
  and the predicate outcome

#### Scenario: Failed restore leaves a provenance record

- **GIVEN** the sibling file satisfies the
  predicate but the restore fails, or
  verification fails so the restore never
  runs
- **WHEN** the step's output is parsed
- **THEN** it MUST contain a deterministic
  line naming the path, the failed step
  (verification, restore, or
  re-verification), and the failure reason,
  on the same channel as the success record

### Requirement: Restore path safety

ID: DCF-FR-007

Before evaluating the churn predicate or
restoring `.uf/sibling-repos.yaml` in any
path (preflight, inspection, overlay sync,
overlay sweep, upkeep), the system MUST
verify the file with this procedure:

1. Resolve `<root>/.uf/sibling-repos.yaml`
   with symlink-resolving canonicalization
   (shell `realpath -e`, Go
   `filepath.EvalSymlinks`, or equivalent),
   where `<root>` is the repository root
   or overlay root the step operates on.
2. Require the resolved path to equal the
   resolution of `<root>` joined with
   `.uf/sibling-repos.yaml` exactly, with
   no surviving `..` segments, and require
   the resolved file to be a regular file
   (not a symlink, directory, or other
   special file).
3. Treat every resolution or stat failure —
   symlink loop (ELOOP), missing path
   (ENOENT), permission denied (EACCES),
   or any other error — as verification
   failure.

When verification fails, the predicate MUST
return false and the restore MUST NOT run:
the file is counted as work and surfaced
through the normal leftover reporting. When
verification succeeds, the restore MUST
invoke git with a fixed argument list
against the fixed relative path
`.uf/sibling-repos.yaml` inside the
verified root (for example `git -C <root>
checkout HEAD -- .uf/sibling-repos.yaml`,
which returns that path's index and
worktree to HEAD and so clears exactly
what the predicate judged, or the
equivalent `git restore --source=HEAD
--staged --worktree`), never
against a resolved absolute path taken from
diff content. The verification and the
restore MUST run as one contiguous step in
that order against the same root, so the
verified root is the root the restore
mutates. When the restore command itself
fails (non-zero exit, permission denied,
disk full, corrupted repository), the file
MUST be counted as work, the failure MUST
be surfaced through the step's normal
reporting, and the step MUST proceed as if
the file were dirty (fail closed).

After a successful restore, the resolution
procedure (steps 1–3) MUST run again
against the same root, so a path
substituted between the verification and
the restore is detected rather than
trusted. When the re-verification fails,
the file MUST be counted as work, the
failure MUST be surfaced through the
step's normal reporting, and the step MUST
proceed as if the file were dirty (fail
closed).

#### Scenario: Symlinked sibling file is never restored

- **GIVEN** `.uf/sibling-repos.yaml` in a
  checkout or overlay is a symbolic link or
  resolves to a path outside the repository
  or overlay root
- **WHEN** any preflight, inspection, or
  sweep step evaluates it
- **THEN** the path-safety verification MUST
  fail, the predicate MUST return false, no
  restore MUST run, and the file MUST be
  counted as work

#### Scenario: Resolution failure is work, never restored

- **GIVEN** resolving or stat-ing
  `<root>/.uf/sibling-repos.yaml` fails
  (symlink loop, missing path, permission
  denied)
- **WHEN** any preflight, inspection, or
  sweep step evaluates it
- **THEN** verification MUST fail, the
  predicate MUST return false, no restore
  MUST run, and the file MUST be counted
  as work

#### Scenario: Restore failure is work

- **GIVEN** path-safety verification passes
  and the sibling file satisfies the churn
  predicate, but the restore command fails
  (non-zero exit, permission denied, disk
  full)
- **WHEN** the restore runs in any path
- **THEN** the file MUST be counted as
  work, the failure MUST be surfaced
  through the step's normal reporting, and
  the step MUST proceed as if the file
  were dirty

#### Scenario: Substitution between verification and restore is detected

- **GIVEN** the sibling file passes
  path-safety verification and the churn
  predicate, and the path is replaced (for
  example with a symlink) between the
  verification and the restore
- **WHEN** the restore completes and
  re-verification runs
- **THEN** the re-verification MUST fail,
  the file MUST be counted as work, and the
  failure MUST be surfaced through the
  step's normal reporting

### Requirement: Untrusted diff data

ID: DCF-FR-008

All evaluation of the sibling file's
`git diff` output MUST treat that output as
untrusted, data-only input. The predicate
and the restore MUST NOT interpolate diff
content into shell commands, MUST NOT
evaluate it (no `eval` or equivalent), and
MUST invoke git with fixed paths and fixed
argument lists. Matching MUST be performed
by reading the diff as data.

#### Scenario: Shell metacharacters in diff content are inert

- **GIVEN** the sibling file's working-tree
  content contains added `local_paths`
  entries whose scalar values include shell
  metacharacters (`$(...)`, backticks, `;`)
- **WHEN** the predicate and restore run in
  any path
- **THEN** the metacharacters MUST have no
  execution effect: the entries are handled
  as data, and the predicate outcome depends
  only on whether every changed line matches
  the `local_paths` entry pattern

## MODIFIED Requirements

(none)

## REMOVED Requirements

(none)
