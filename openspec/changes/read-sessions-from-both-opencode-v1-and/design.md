# Design

## Context

`internal/dispatch` judges a run by listing
sessions (`opencode session list --format json`
-> `rawSession` in `dispatch.go`) and
exporting the chosen session
(`opencode export` -> `exportedSession` in
`finish.go`, plus `usageSession` in `usage.go`).
OpenCode v2 changes `export` message shapes and
renames the `task` tool to `subagent`. Today
parsing is v1-only, so a v2 host would be
misjudged or lost. See proposal.md Why for
motivation; specs cover required behaviours.

Current version tracking (`ocversion.go`: cached
per machine key, `ocVersionTTL` 5m) is display-
only. It is not consulted at point of use when
parsing sessions.

## Goals / Non-Goals

**Goals:**

- Parse both v1 and v2 shapes for `rawSession`
  and `exportedSession` (and `usageSession`)
  at the point of use, with version-aware
  dispatch.
- Preserve v1 behaviour and fixtures bit-for-
  bit; add v2 fixtures from a real pinned
  binary.
- Make the five behaviours listed in the issue
  (find session, final message, model, usage,
  session errors, last auto-question, child
  sessions) work identically on v2, including
  the `task` -> `subagent` rename.
- Fail closed on unknown shapes: never return
  ok; produce `unknown`.

**Non-Goals:**

- Changing prompts, agents, or epic #1105's
  other pieces (fleet plugins, rollout,
  lean plumbing).
- Supporting a third major or auto-detecting
  inside the export payload (version comes
  from `opencode --version` / scan line).
- Rewriting the opencode version display
  beyond reusing it at point of use.

## Decisions

### D1 — Version-dispatched parsing, not shape sniffing

Parse by the host's known major at the point
of use, not by sniffing the JSON shape.
Sniffing would silently accept a drifted shape.
A dedicated decoder per major is explicit and
testable.

Alternatives: keep v1-only (rejected — breaks
v2 fleet), sniff by probing for a v2-only
field (rejected — fragile, no version
signal).

Open question: if v2 changes the session-list
array shape, the same dispatch applies.

### D2 — Reuse ocVersion, keyed per machine + user

`ocVersionEntry` gains a per-principal key so
a shared host can hold v1 for one user and v2
for another, matching the issue's "machine and
user". The lookup moves to the session/export
call site, refreshing when stale (>TTL) or
absent, rather than relying on a periodic
display poll.

A `versionFor(Machine) -> major` helper
normalizes `parseOpencodeVersion` ("1.14.2",
"2.x.x") to `1` or `2`; an unparseable
version makes the next step fail closed.

### D3 — Additive decoders for rawSession / exportedSession

`rawSession` and `exportedSession` keep their
existing struct tags for v1 and add v2-tagged
fields with custom unmarshalers that populate
the canonical fields. Example: v2 may move
`info` or `parts` or rename their keys; the
decoder normalizes to the existing outcome
shape. `judgeSession` and `childSessions`
then operate on the normalized view.

Untrusted fields are validated where they
reach a boundary: `sessionId` enters export
argv and sessionTree SQL and is checked
against its shape. `Directory` is only
compared (`samePath`) and `Title` is
display/match text, so neither reaches a
command, path, or API URL today; a future use
at a boundary adds validation first.

Unknown shape: an export that parses as JSON
but matches neither decoder returns a typed
`errUnknownShape`; `readOutcome`/`judgeSession`
turn it into `outcome{reason: "unknown shape"}`
with `code == nil` so `finishRecord` records
`unknown`, never `ok`.

### D4 — One shared tool-name predicate

`childSessions` accepts both `"task"` and
`"subagent"` tool names. The check lives in
one shared predicate — `isTaskTool(tool)`:
`tool == "task" || tool == "subagent"` — not
a version branch, so a transitional host that
emits either is handled. Both call sites —
`childSessions` in finish.go and the
usage/sessionTree walk in usage.go — use the
single predicate, so a future rename changes
one place. Deduplication and non-background
filtering stay as today.

### D5 — Fixture capture from pinned v2 binary

v2 fixtures are captured by running the pinned
binary (e.g. `opencode` v2.0.1) against a
minimal run that exercises each behaviour,
then committing the raw JSON under
`internal/dispatch/testdata/opencode-v2-*.json`.
The pin is content-addressed: the binary's
version, its commit SHA (or SHA256 checksum),
and each fixture's SHA256 are recorded in
`internal/dispatch/testdata/pin.json` — the
canonical provenance record for this change,
read by the fixture-integrity test, which
fails when a committed fixture's hash drifts,
so a replaced binary or a hand-edited fixture
is detected, not just discouraged. Provenance
is metadata about testdata, not test logic,
so it lives beside the fixtures rather than
in a test-file header. No fixture is edited
by hand.

## Risks / Trade-offs

- [Mixed-version cache races] A shared host
  could flip a user from v1 to v2 between the
  list and the export -> read version at each
  call site, not once per finish flow.
- [Version probe cost] Extra `opencode
  --version` on a stale entry adds one ssh
  round trip; mitigated by 5m TTL and point-
  of-use only when the entry is absent/stale.
- [False unknown] Over-strict decoders could
  mark a valid v2 export unknown -> decoders
  are permissive on optional fields, strict
  only on required discriminators; covered by
  golden fixtures.
- [Fixture drift] v2 binary moves shape again
  -> pin recorded; a shape change after this
  change needs a follow-up with new fixtures,
  not silent sniffing.

## Migration Plan

- No migration: v1 code paths unchanged; v2
  paths additive.
- Rollout: merge, deploy to hub, then upgrade
  fleet machines one user at a time; a host
  with both versions stays correct.
- Rollback: revert the change; v1 resumes as
  before; v2 hosts return to misjudged until
  re-upgraded (acceptable, as before).

## Open Questions

- None — any genuine v2 shape ambiguity beyond
  the five listed behaviours would be marked
  with the spec marker and resolved before
  implementation. The `task` -> `subagent`
  rename is the only tool rename in scope for
  this change.

