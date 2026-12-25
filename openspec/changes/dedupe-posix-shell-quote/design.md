# Design

## Context

See `proposal.md` — Why for the review finding and
remaining duplicate. Verified on `main` at commit
3eec57f:

- `lean.Quote` (`internal/lean/remote.go:28`) is
  exported; `dispatch.shellQuote`
  (`internal/dispatch/machine.go:177`) delegates to
  `lean.Quote`; `shellQuoteTilde` builds on it.
- `slacknotify.shellQuote`
  (`internal/slacknotify/slacknotify.go:167`) is an
  identical private copy: `"'" +
  strings.ReplaceAll(s, "'", '\'\'') + "'"`, from
  a47bd71, predating 76e6fa8.
- `slacknotify` imports only stdlib plus
  `internal/config`; `lean` imports `internal/config`,
  `internal/gh`, `internal/model` and the Claude
  protocol layer. Importing `lean` from slacknotify
  would pull that graph into a lightweight notifier.
- A fourth verbatim copy, found by the D3 grep
  proof during implementation: `shellWord` in
  `cmd/gh-hud/toolkit_hub.go` quotes-if-needed and
  otherwise carries the identical `'\''` escape
  (from 70bb9bd, 2026-11-30). The original
  inventory above, taken at `main` @ 3eec57f,
  scanned only `internal/`; task 2.4 folds this
  copy's escape arm into the shared package, guard
  intact.

Constraints: behavior MUST NOT change; tests MUST keep
covering every call site. Clients and hubs upgrade
separately is not affected (no proto change), but the
shared code MUST stay backward-compatible as an
internal API.

## Goals / Non-Goals

**Goals:**

- Deduplicate the `'\''` escaping to one stdlib-only
  implementation without changing output for any
  input.
- Preserve test coverage: direct escaper tests plus
  call-site assertions for lean, dispatch, and
  slacknotify.
- Keep slacknotify lightweight; avoid new heavy
  dependencies.
- Keep churn minimal: import and delegation edits
  only, no logic changes.

**Non-Goals:**

- Changing quoting semantics (double-quote mode,
  different escaping, tilde rules).
- Renaming `lean.Quote` away or removing the dispatch
  wrapper names.
- Altering which arguments are quoted at each site.
- Adding proto fields, config, or hub API changes.

## Decisions

### D1: New stdlib-only package for the escaper

**Choice**: Create `internal/shellquote` containing
only stdlib code (name locked per spec review: the
Go package is `shellquote` — package names carry no
hyphen — and the openspec capability is
`shell-quote`):

```go
func Quote(s string) string
func QuoteTilde(s string) string
```

Both are the verbatim `ReplaceAll` / tilde logic,
with GoDoc citing the POSIX rule and the deduplication.

**Why**: `slacknotify` cannot import `lean` without
dragging `internal/gh` and `internal/model`;
`dispatch` already imports `lean` but the dependency
direction is wrong for a primitive. A leaf package
with `import "strings"` only is importable everywhere
and cannot create cycles. The review comment's
"suggested approach" lists this arm first.

**Alternatives**:

- Export `lean.Quote` only (current state for
  dispatch). Rejected for slacknotify: unacceptable
  dependency cost and layering violation.
- Keep `dispatch` as owner and have slacknotify
  import `dispatch`. Rejected: `dispatch` is heavy
  (ghws, herdr, ssh) and the wrong layer for a
  quoting primitive.
- Copy to `internal/config`. Rejected: config is for
  configuration, not shell primitives; pollutes its
  scope.

### D2: Naming and surviving local wrappers

**Choice**: Shared package exports `Quote` and
`QuoteTilde`, mirroring `lean.Quote`'s existing name
so `lean` can remain `func Quote(s string) string {
return shellquote.Quote(s) }` without churn. Dispatch
keeps `shellQuote` / `shellQuoteTilde` as thin
delegates (`return shellquote.Quote(s)`) to preserve
hundreds of call sites and grep history; slacknotify
calls `shellquote.Quote` directly and removes its
private copy.

**Why**: Minimizes diff, preserves ergonomics where
long-lived wrappers exist, and keeps the public
`lean.Quote` stable for `dispatch`'s existing import.
A future follow-up could consolidate names, but is
out of scope for this deduplication.

**Alternatives**:

- Rename everything to `shellquote.ShellQuote`.
  Rejected: noisier diff, breaks `lean` history.
- Remove dispatch wrappers entirely. Rejected:
  touches every dispatch call site across a dozen
  files for no behavior gain.

### D3: Migration is pure delegation

**Choice**: Each former duplicate becomes:

```go
// lean/remote.go
func Quote(s string) string { return shellquote.Quote(s) }
// dispatch/machine.go
func shellQuote(s string) string {
  return shellquote.Quote(s)
}
func shellQuoteTilde(p string) string {
  return shellquote.QuoteTilde(p)
}
// slacknotify/slacknotify.go — delete shellQuote, import shellquote
```

No other file changes logic. Verify by `grep -rn
ReplaceAll.*'\''.*internal --include="*.go"` listing
only the shared package after migration.

**Why**: Atomic, reversible, and provable: the grep
becomes the deduplication proof.

### D4: Testing preserves both layers

**Choice**:

- Shared package carries the canonical table test
  (migrated from `lean.TestQuote`:
  `plain`, `a b`, `a'b`, `EVIL') ;; …`) plus an
  injection-through-shell check that `bash -c 'printf
  %s quoted'` returns the input verbatim, and a
  `QuoteTilde` table (`~`, `~/a b`, `~/it's`,
  non-tilde cases).
- `lean.TestQuote` and `dispatch.TestShellQuote` stay
  (or delegate) as regression coverage that the
  wrappers still quote correctly; they become thin
  wrappers over the same table but keep their
  package-local signal.
- `slacknotify` gains one `'`-containing case (for
  example ref `o/r#'7`) plus an assertion that its
  built command line contains `'it'\''s'` through the
  shared path; existing fake-Runner assertions remain.
- Existing dispatch call-site suites (finish, procgroup,
  upkeep_opencode, etc.) continue to assert exact
  quoted lines and are not duplicated.

**Why**: Meets "tests must keep covering every call
site": direct unit for the primitive plus preserved
call-site assertions. No timing-dependent tests.

**Alternatives**:

- Delete all but the shared test. Rejected: loses
  per-package signal the issue requires.
- Add only an integration test. Rejected: would not
  cover the `'\''` path in slacknotify.

## Risks / Trade-offs

- [Name bikeshed on new package] → Resolved per
  spec review: `internal/shellquote` is locked
  across proposal, design, spec and tasks; the
  capability keeps the kebab-case `shell-quote`.
- [Import cycle accidentally introduced] → Shared
  package imports only `strings`; verify with
  `go list -f '{{.Deps}}' ./internal/shellquote`.
- [Missed duplicate remains] → Grep proof in D3 is
  the merge gate; CI can enforce via vet check.
- [Slacknotify test never exercised `'` path] →
  The new case is required before marking the change
  done; it is the only previously-uncovered branch.
- [Behavior drift from wrapping] → Wrappers are one
  line; table tests lock the output byte-for-byte.

## Migration Plan

1. Deploy the new package and wrappers in one PR
   (this change). No config or data migration.
2. Cut a new `gh-hud` binary; the hub and any
   machine's dispatcher pick up the new quoting on
   next run. No rollout flag needed: the behavior is
   identical.
3. Verify with `make ci` (`go vet`, `go test -race
   -shuffle=on ./...`, coverage floor) and the grep
   proof.
4. Rollback is reverting the PR: reintroduce the
   private copies, no data harm — quoting output is
   unchanged either way.

## Open Questions

None. Where the escaper lives (D1), which local names
survive (D2), and what tests prove each layer (D4)
are resolved above. Any follow-up rename or lint rule
to forbid future duplicates can be a separate change.
