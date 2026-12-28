# Proposal

## Why

The supervisor drafts replies to review threads that wait on the
owner, then holds the draft until approved. Today the draft's
stamp is `HeadOID|UpdatedAt|ThreadOpen`. Any activity that bumps
`UpdatedAt` — a label, a CI result, a reaction, an unrelated
comment — invalidates the draft and starts another run. That
wastes agent capacity and delays the owner, for no new review
signal.

## What Changes

- `reviewStamp` in `internal/dispatch/replies.go` stops using
  `UpdatedAt`. The stamp instead depends on the PR's head commit
  and the last comment of each thread that waits on the owner.
- Labels, CI results, reactions, and comments outside waiting
  threads no longer cause a re-draft.
- A new head commit or a new comment in a waiting thread still
  does cause a re-draft.
- A refresh that could not read thread comments (rate-limited)
  is left to #998. This change does not change that path and
  keeps the stamp's dependencies limited to data already read by
  `internal/model/threads.go` and `BuildPRItem`.
- API change is additive only: `Item` gains `review_reply_stamp`
  so the stamp component crosses the wire (the repo's
  four-things rule; design D6). Existing fields keep their
  meaning. No config change. No change to when a
  case opens or to how posting verifies the draft's
  `LastComment`.

## Capabilities

### New Capabilities

- `dispatch-review-replies`: lifecycle of a drafted review-reply
  case — when a draft is valid, when it lapses, and what state
  a re-draft depends on.

### Modified Capabilities

None. `openspec/specs/` has no prior capability for this
behavior; the change establishes the first.

## Impact

- Code: `internal/dispatch/replies.go` (`reviewStamp`,
  `reviewCasesLocked`, `CaseFacts.Stamp` usage). Read-only
  use of `model.Item` fields already populated by
  `internal/model/threads.go` (`readThreadComments`) and
  `internal/model/pr.go` (`BuildPRItem` deciding `ThreadOpen`).
- No storage-format change except the meaning of
  `CaseFacts.Stamp`; the only proto change is the additive
  `Item.review_reply_stamp` field (design D6). Existing stamps
  from before the change will mismatch once and cause one
  re-draft; that is acceptable.
- Part of epic jflowers/gh-hud#1029. This change covers only
  #1031; the epic's other pieces are separate runs. No edit to
  the epic issue body is needed (progress is via comment
  between `epic:status` markers).
- Risk: very low blast radius — one function and its caller.
  Watch GitHub budget: no new queries.

## Constitution Alignment

Assessed against `.specify/memory/constitution.md`.

- **I. The Owner Decides**: PASS. A drafted reply is still a
  proposal; posting still waits for the owner's approval. The
  change only decides when a fresh draft is prepared.
- **II. Never Lose Work**: PASS. A lapsed draft is replaced
  by a re-draft, and an unchanged stamp keeps the pending
  draft. Nothing is discarded beyond what already lapses
  today — the change reduces needless re-drafts.
- **III. Fail Closed, and Say Why**: PASS. A waiting thread
  whose last comment cannot be read makes the stamp unknown:
  the prior stamp is kept, no run starts, and the gap stays
  visible for #998 to surface.
- **IV. One Hub, Many Clients**: PASS. The only API change is
  the additive `Item.review_reply_stamp` field (design D6);
  existing fields keep their meaning, and mixed-version
  clients and hubs keep working together. `CaseFacts.Stamp`
  stays an opaque token whose
  meaning ("the PR state a draft holds for") is unchanged.
- **V. Least Access**: PASS. No new GitHub query — the
  existing `readThreadComments` batch gains a field. The ids
  are used only inside an opaque stamp string, never in a
  command, path, or API URL.
- **VI. Tests Prove Behavior**: PASS. Every requirement has
  a scenario, and tasks 3.1–3.5 give each a test that fails
  without the change.
