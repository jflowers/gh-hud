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
  `internal/slacknotify/slacknotify.go`; import
  adjustments only, no logic change.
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

Assessed against the org constitution
(`.specify/memory/constitution.md`).

### I. Autonomous Collaboration

**Assessment**: PASS

The change keeps cross-package quoting autonomous:
no new coordination surface, no runtime dependency
on a heavy package from a lightweight one, outcomes
remain self-describing through the same return
values.

### II. Composability First

**Assessment**: PASS

Extracts a composable, stdlib-only primitive
instead of coupling slacknotify to lean's graph.
The shared package has no dependencies beyond
stdlib and is open to reuse without layering
violation.

### III. Observable Quality

**Assessment**: PASS

Behavior is observable through exact string
comparisons. Existing call-site tests that assert
command lines (for example slacknotify's fake Runner
asserting `'/opt/gsn' 'nudge' …`) continue to
prove the contract without timing or subprocess
dependence.

### IV. Testability

**Assessment**: PASS

The shared escaper is a pure function with table
coverage including the `'\''` path; call-site
tests remain independent with fresh state and
assert exact results.

### V. Security by Default

**Assessment**: PASS

Quoting is a security boundary for shell
injection; centralizing the single correct
implementation reduces drift risk. No inputs
bypass validation and no new privilege is added.
