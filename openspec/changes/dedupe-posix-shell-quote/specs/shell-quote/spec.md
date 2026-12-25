# Spec Delta

## Requirement Numbering

This change allocates `shell-quote-FR-001` through
`shell-quote-FR-003` for its three added requirements.
The range `shell-quote-FR-004` through
`shell-quote-FR-010` is reserved for future changes of
the `shell-quote` capability. No sibling capabilities
exist yet: `openspec/specs/` is empty and this change
establishes the first capability.

## Purpose

Provide a single, stdlib-only POSIX shell single-quote
escaper shared across the codebase so that shell quoting
is correct, consistent, and does not require heavy
package dependencies.

## ADDED Requirements

### Requirement: Single POSIX single-quote escaper

shell-quote-FR-001

The system MUST provide a single POSIX single-quote
escaper that wraps any string in single quotes and
escapes embedded single quotes as `'\''`, with no
behavior change from the current verbatim form.

#### Scenario: Plain and spaced strings stay quoted

- **GIVEN** inputs `plain` and `a b`
- **WHEN** the escaper quotes each input
- **THEN** it returns `'plain'` and `'a b'`
  respectively

#### Scenario: Embedded single quote uses '\''

- **GIVEN** input `a'b` containing a single quote
- **WHEN** the escaper quotes it
- **THEN** it returns `'a'\''b'`

#### Scenario: Hostile shell metacharacters stay inert

- **GIVEN** input `EVIL') ;; *) echo pwned`
- **WHEN** the escaper quotes it
- **THEN** it returns
  `'EVIL'\'') ;; *) echo pwned'` and a shell that
  evaluates `printf %s quoted` prints the input
  verbatim without executing `echo pwned`
  (checked where a POSIX shell is available; the
  check skips, rather than fails, under Go's
  short-test mode or where none is found)

#### Scenario: Empty string quotes as an empty argument

- **GIVEN** the empty string
- **WHEN** the escaper quotes it
- **THEN** it returns `''` — a quoted empty
  argument, never a bare empty word

#### Scenario: Newlines and control characters stay inert

- **GIVEN** an input embedding a newline, such as
  `two\nlines`
- **WHEN** the escaper quotes it
- **THEN** it returns `'two\nlines'` with the
  newline inert inside the single quotes, so a
  shell reads one word rather than two commands

### Requirement: Tilde-aware quoting preserves leading tilde

shell-quote-FR-002

The system MUST provide a tilde-aware quoting helper
that preserves a leading `~` or `~/` unquoted for
home-directory expansion and quotes the remainder
with the single-quote escaper, while all other inputs
are quoted exactly as by the single-quote escaper.

#### Scenario: Bare tilde stays unquoted

- **GIVEN** input `~`
- **WHEN** the tilde helper quotes it
- **THEN** it returns `~`

#### Scenario: Tilde-slash preserves prefix

- **GIVEN** input `~/a b/c` and `~/it's`
- **WHEN** the tilde helper quotes each
- **THEN** it returns `~/'a b/c'` and
  `~/'it'\''s'` respectively

#### Scenario: Non-tilde paths are fully quoted

- **GIVEN** input `/abs/path` and `~user/x`
- **WHEN** the tilde helper quotes each
- **THEN** it returns `'/abs/path'` and
  `'~user/x'`

### Requirement: No duplicate POSIX single-quote escaping

shell-quote-FR-003

No package MUST reimplement the `'\''` POSIX
single-quote escaping; every call site that needs
POSIX single-quote quoting MUST use the shared
escaper, and the shared package MUST have only
stdlib dependencies.

#### Scenario: Slacknotify uses the shared escaper

- **GIVEN** a slacknotify nudge for ref `o/r#7`
  where the command and ref contain a single quote
  such as `it's`
- **WHEN** the notifier builds its shell command
- **THEN** the resulting line contains
  `'it'\''s'` produced via the shared escaper and
  no local `shellQuote` reimplementation exists in
  `internal/slacknotify`

#### Scenario: Lean and dispatch share the same source

- **GIVEN** the codebase after the change
- **WHEN** scanning for `strings.ReplaceAll` with
  the `'\''` pattern outside the shared package
- **THEN** no occurrence is found; `lean.Quote`
  and `dispatch.shellQuote` both delegate to the
  shared implementation

## MODIFIED Requirements

None. This change establishes the `shell-quote`
capability; there is no existing requirement to
modify.

## REMOVED Requirements

None. No existing requirement is removed.
