# Proposal

## Why

On 2026-12-26 the supervisor correctly answered a
`release_due` case ("release v0.8.1") yet gh-hud discarded
it: the first answer's summary was over 300 chars so it
was refused, and the retry that fixed the meaning but
dropped the json fence was also refused. With only one
retry and a fence-only parser, a valid answer is lost
when formatting alone fails.

## What Changes

- `agentJSON` accepts a bare final JSON object as well as
  the fenced ` ```json ` block. The fenced form stays
  preferred; the bare form is accepted only when the
  whole final message is exactly one JSON object.
- An over-long `summary` is clipped to 300 chars with a
  note (e.g. `[clipped]`), not refused. Every other
  validation stays as strict as today.
- When both attempts fail, the proposal records and shows
  the actual refusals, not a generic "no answer".
- A golden replay test replays the 2026-12-26 release
  answers and asserts the decision becomes
  `release v0.8.1`.

This is one slice of epic #1029; other slices are out
of scope.

## Capabilities

### New Capabilities

- `supervisor-answer`: how the supervisor's answer is
  parsed (fenced or bare JSON), how an over-long summary
  is clipped with a note, how dual refusals are surfaced,
  and the replay guarantee for the 2026-12-26 case.

### Modified Capabilities

None.

### Removed Capabilities

None.

## Impact

- **Code**: `internal/dispatch/supervisor_run.go`
  (`agentJSON`, `lastJSONBlock`, `askAgent` refusal
  handling), `internal/dispatch/supervisor.go`
  (`checkDecision` summary bound), and
  `internal/dispatch/release_due.go`
  (`releaseAnswer.decision` summary bound). No new
  dependencies, no config, no proto.
- **Behavior**: valid answers previously refused on fence
  or length now apply; clipping adds a visible note.
  Other bounds (case id, kind, tag, fix_pr, options
  count, action kinds, repo scope) stay rejecting.
- **Tests**: new unit tests for bare-JSON parsing and
  clipping; updated refusal tests; golden replay test for
  the 2026-12-26 answers.
- **Docs**: `CHANGELOG.md` Unreleased entry; no README
  change beyond the behavior note.

## Constitution Alignment

Assessed against gh-hud's constitution
(`.specify/memory/constitution.md`).

### I. The Owner Decides

**Assessment**: PASS. No new auto-action is added. The
change only lets a correctly-decided proposal that was
lost to formatting reach the owner (or `act` mode) as
before. Release, gate, and permission gates keep their
owner-only check.

### II. Never Lose Work

**Assessment**: PASS. The supervisor's correct work is no
longer discarded on two fixable formatting issues. State
file handling (temp-file + rename, 0600) is untouched.

### III. Fail Closed, and Say Why

**Assessment**: PASS. Strict validation stays. Clipping
is the one stated exception and is marked in the note.
Dual refusals are now visible rather than replaced by
"found no answer". A malformed or missing JSON still
fails closed with its reason.

### IV. One Hub, Many Clients

**Assessment**: PASS. Change is hub-only
(`internal/dispatch`). No snapshot or proto change;
clients keep working with older hubs.

### V. Least Access

**Assessment**: PASS. No new external access. Inputs are
still the agent's text and the case facts; `agentJSON`
still treats GitHub/agent text as data to validate, not
to execute.

### VI. Tests Prove Behavior

**Assessment**: PASS. Every behavior shift is pinned by a
test that fails without it: bare-object acceptance,
clipped-summary acceptance, dual-refusal surfacing, and
the 2026-12-26 replay that yields "release v0.8.1".
