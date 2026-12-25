# Proposal

## Why

Review of PR #700 (LOW, `internal/lean/remote.go:28`
— divisor-architect) found `quote` reimplements the
same `'\''` POSIX escaping as `shellQuote` /
`shellQuoteTilde` in `internal/dispatch`
(default pack CS-004). The package boundary blocks
reuse of the unexported helpers, leaving a DRY
violation that invites drift.

The lean-vs-dispatch arm is already resolved:
commit 76e6fa8 exports `lean.Quote` and makes
`dispatch.shellQuote` a thin delegate. The remaining
full duplicate is `slacknotify.shellQuote`
(`internal/slacknotify/slacknotify.go:167`), landed in
a47bd71 before 76e6fa8, with identical text:
`"'" + strings.ReplaceAll(s, "'", '\'\'') + "'"`.
Slacknotify is lightweight (stdlib plus
`internal/config`); importing `internal/lean` would drag
its full graph (`internal/gh`, `internal/model`,
Claude Code protocol) into the notifier. The review
comment's other arm — extract a shared internal
package — avoids that layering cost and closes the
finding.

## What Changes

- **Introduce a shared stdlib-only escaper** in a
  small internal package (for example
  `internal/shellquote`) that exports the POSIX
  single-quote escaper and its tilde-aware variant.
  The implementation MUST be the verbatim
  `"'" + ReplaceAll` form with no behavior change.
- **Migrate every call site to the single source**:
  `slacknotify.shellQuote`,
  `dispatch.shellQuote` / `shellQuoteTilde`, and
  `lean.Quote`. `lean.Quote` MUST remain exported as
  an alias or delegate for compatibility, since
  `dispatch` currently imports `lean` for it.
  Also `shellWord`'s escape arm in
  `cmd/gh-hud/toolkit_hub.go` — a fourth verbatim
  copy the original inventory missed, found by the
  D3 grep proof; its quote-if-needed guard stays,
  the escape arm delegates.
- **Local naming survives where ergonomic**:
  `dispatch` MAY keep `shellQuote` /
  `shellQuoteTilde` as thin wrappers around the shared
  package; other consumers call the shared package
  directly. No new exported behavior beyond the
  escaper.
- **Behavior MUST NOT change**: output byte-for-byte
  identical for all inputs, including strings that
  contain `'` (the `'\''` path).
- **Tests MUST keep covering every site** after the
  move: a direct table test of the shared escaper
  plus the existing call-site assertions (lean,
  dispatch, slacknotify) that verify exact quoted
  command lines.

Not changing: quoting semantics, tilde-expansion
rules, which call sites quote what, or any CLI / API
surface.

## Capabilities

### New Capabilities

- `shell-quote`: Single POSIX shell single-quote
  escaper and its tilde-aware variant, shared across
  packages without dragging heavy dependency graphs.

### Modified Capabilities

None. `openspec/specs/` is empty; this change
establishes the first capability and does not modify
an existing spec's requirements.

## Impact

- **Code**: New package `internal/shellquote`
  (or equivalent stdlib-only name); edits to
  `internal/lean/remote.go`, `internal/dispatch/machine.go`,
  `internal/slacknotify/slacknotify.go`, and
  `cmd/gh-hud/toolkit_hub.go` (escape arm of
  `shellWord` only); import adjustments only, no
  logic change.
- **Tests**: New direct tests for the shared package
  (migrated tables from `lean.TestQuote` and
  `dispatch.TestShellQuote`); slacknotify gains a
  `'`-containing case; all existing dispatch and lean
  tests continue to pass through the shared path.
- **Dependencies**: None beyond stdlib for the shared
  package; slacknotify stays lightweight.
- **Out of scope**: Changing escaping semantics,
  adding double-quote or other shell quoting modes,
  or renaming `lean.Quote` away.

## Constitution Alignment

Assessed against gh-hud's own constitution
(`.specify/memory/constitution.md`, principles
I-VI). Corrected per spec review: this table
originally cited the org template's principles,
which do not govern this repo.

### I. The Owner Decides

**Assessment**: PASS

The change is a prepared-and-proposed refactor:
it merges nothing, cuts nothing and clears no
gate on its own. It lands through a pull request
with CI passing and an approving review.

### II. Never Lose Work

**Assessment**: PASS

Pure delegation refactor: no state files, no
resets, no discards of uncommitted work. Rollback
is reverting the PR, and quoting output is
identical either way.

### III. Fail Closed, and Say Why

**Assessment**: PASS

No new failure paths: quoting output is
byte-for-byte identical for every input, and every
existing error message is unchanged. The
deduplication is provable (the grep proof in
design D3) rather than assumed.

### IV. One Hub, Many Clients

**Assessment**: PASS

No proto field, API or snapshot changes: the hub
and its clients keep their contract untouched.
The refactor is internal Go code only, additive
at the package level.

### V. Least Access

**Assessment**: PASS

Quoting is the validation that keeps text from
GitHub, agents and clients inert before it reaches
a command. Centralizing one correct implementation
strengthens that boundary; no new GitHub access,
token or privilege is added.

### VI. Tests Prove Behavior

**Assessment**: PASS

No behavior change to assert as a user-visible
delta, but every call site stays under exact-output
tests (lean, dispatch, slacknotify command lines),
the shared escaper gains a byte-for-byte table
including the `'\''` path, and the bash injection
check skips where bash is unavailable rather than
failing. Tests stay offline, unordered and
timing-free.
