# Design

## Context

See `proposal.md` — Why. Current supervisor parsing is
fence-only: `agentJSON` calls `lastJSONBlock` which looks
for ```` ```json ```` … ```` ``` ```` and fails otherwise.
A retry keeps the finding but must still emit a fence.
`checkDecision` and `releaseAnswer.decision` reject any
summary over 300 chars with `errors.New`. `askAgent`
keeps only the last refusal in `lastErr`, so a case that
fails twice shows a generic "found no answer" with the
last error only.

Files to change: `internal/dispatch/supervisor_run.go`
(`agentJSON`, `lastJSONBlock`, `askAgent`,
`parseProposal`), `internal/dispatch/supervisor.go`
(`checkDecision`), `internal/dispatch/release_due.go`
(`releaseAnswer.decision`). No new config or proto.

## Goals / Non-Goals

**Goals:**

- Bare-object fallback that accepts a correct answer
  even when the agent drops the fence on retry.
- Clip-not-refuse for summary length, with a visible
  marker, keeping every other bound rejecting.
- Surface both refusals when two attempts fail so the
  case note explains what to fix.
- Golden replay test that proves the 2026-12-26
  `v0.8.1` case now succeeds.

**Non-Goals:**

- Changing any other validation (case id, kind, tag,
  fix_pr, option count, action kinds, repo scope).
- A second retry or new retry budget; the existing
  single-retry loop stays.
- General Markdown/JSON heuristics beyond "whole final
  text is one object".

## Decisions

### D1: Bare JSON only when whole trimmed text is one object

**Choice:** After `lastJSONBlock` returns `!ok`, trim the
extracted `text` (the concatenated `type:text` payloads)
and test if it is exactly one JSON object:
`strings.HasPrefix(trimmed,"{")`,
`strings.HasSuffix(trimmed,"}")`,
`json.Valid(trimmed)` and a single `json.Decoder`
decode with no trailing tokens. If so, return that text;
otherwise return the original "no fenced json block"
error.

**Why:** The done-when says "a final message that is
exactly one JSON object is accepted without a fence."
Treating only the whole trimmed text as candidate
avoids false positives from prose + JSON or JSON + prose,
and keeps fenced form preferred.

**Alternatives:** Regex for ```json or scanning for any
`{...}` substring — rejected: too permissive, would accept
prose-embedded JSON and break the "exactly one" rule.

### D2: Clip in validation, not in parsing

**Choice:** Add `clipSummary(s string) (string,bool)` to
`supervisor.go` and call it from `checkDecision`'s
`DecideEscalate` branch and from `releaseAnswer.decision` —
the release path shares the same helper. It is rune-aware:
it counts with `utf8.RuneCountInString`, never bytes, so a
multi-byte character is never split. It clips to
`maxSummaryRunes = 300` runes TOTAL, with the fixed
`clippedMarker` ("… [clipped]") inside the count, so a
clipped summary is exactly 300 runes. It expects trimmed
input — both callers `TrimSpace` the summary before bounding
it, and `clipSummary` never trims itself. When clipped, the
caller stores the returned text as its summary
(`dec.Summary` in `checkDecision`; the clipped `sum` both
release branches compose from), and the marker inside the
stored summary is the clip's whole provenance: `Decision`
has no Note field, and no clipped flag or note is threaded
out. Return nil instead of the "over 300" error.

**Why:** Summary length is a presentation bound, not a
safety bound. Clipping preserves the decision while making
the truncation visible. Tag, fix_pr, options count, action
kinds, and repo scope remain rejecting per
"other validation stays as strict".

**Alternatives:** Clip in `agentJSON` — rejected: parsing
should stay format-only; length is a domain rule owned by
the checkers. Clip silently — rejected: owner must see the
marker per the requirement.

### D3: Join refusals in askAgent

**Choice:** In `askAgent`, keep `firstErr` on the first
attempt and `lastErr` on the second. On final failure
return `fmt.Errorf("refused: %v; retry refused: %w",
firstErr, lastErr)` (or the single error when only one
attempt ran). `runCase` and `runReleaseCase` clip this
joined error into the proposal's `Note` and the case's
reason, so both messages stay visible. The no-answer
escalation's summary becomes
"the supervisor found no answer: " + joined.

**Why:** Today only the last refusal survives. Joining
preserves both without changing the retry budget or the
proposal shape. The case note already truncates via
`clip(...,200)` for display; the full joined error stays
in `p.Note`.

**Alternatives:** Store an array of refusals on
`Proposal` — rejected: new field would be a proto/snapshot
change; the joined error fits existing `Note`.

### D4: Golden replay fixture

**Choice:** Add `testdata/supervisor-20261226-*.json` or
inline byte slices capturing the two real agent outputs:
first output: fenced json with `summary` >300 chars for
`release v0.8.1`; second output: bare `{"kind":"release",
"tag":"v0.8.1","summary":"…"}`. Test feeds them via
`fakeSupervisor`/`fakeReleaseAsk` into `askAgent` and
`releaseAnswer.decision` and asserts the final decision
is `release v0.8.1` not `NoAnswer`.

**Why:** Reproduces the exact incident. Keeping the two
raw outputs as fixtures makes the test fail without the
fix and pass with it, per constitution VI.

## Risks / Trade-offs

- **Over-permissive bare JSON** → Validate strictly:
  only whole trimmed text, `json.Valid`, single value,
  object kind. Mitigation: tests for surrounding prose
  and for array/primitive.

- **Clipped summary hides meaning** → Always set note
  with original length and clipped marker. Mitigation:
  the TUI still shows full clipped summary + note.

- **Joined error too long for UI** → `clip(...,200)`
  already bounds the stage reason; `p.Note` keeps full.
  No new truncation needed.

- **Old clients see clipped text** → No proto change;
  clipped summary is still a string, so older hubs/clients
  render it.

## Migration Plan

Deploy is code-only. No state migration: existing
proposals with `NoAnswer` stay as history; new runs use
the new parsing. Rollback is reverting the three files.

## Open Questions

None — all needed facts are in the issue and the
incident replay. Any remaining phrasing (exact clipped
suffix) is fixed in tasks and pinned by tests.
