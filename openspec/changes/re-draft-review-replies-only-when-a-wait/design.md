# Design

## Context

See proposal.md for why `UpdatedAt` causes spurious re-drafts.

Current state:

- `reviewStamp` (`internal/dispatch/replies.go:78`) is
  `HeadOID|UpdatedAt|ThreadOpen`. `reviewCasesLocked` builds
  `CaseFacts{PRs:[N], Stamp}` for each `review_reply` case and
  `superviseAndRebuild` / `trainPlan` lapses a decision when
  `Facts.equal` finds `Stamp` changed.
- Model refresh already pays for thread comments. `prSearchQuery`
  reads the newest 50 threads, `olderThreads` pages further,
  and `readThreadComments` (`internal/model/threads.go:162`)
  batches 50 thread IDs to fetch opener and last comment
  author/body. `BuildPRItem` (`internal/model/pr.go:453`)
  classifies each thread (resolved, by bot, last author is me,
  outdated-by-bot, `botResolved`) and counts `Thread`,
  `ThreadOpen`, `BotThread`, `DoneThreads`, etc. The refresh
  fetches once per interval and reuses it for ranking, the
  train, and the supervisor.
- `Item.ThreadOpen` is the count of human-opened threads whose
  last comment is not mine. The count alone cannot tell
  whether a waiting thread got a new comment; `UpdatedAt` was
  the coarse proxy.
- Dispatch's `readThreads` for drafting reads the same threads
  again via GraphQL (`replies.go:169`) to get the last 10
  comments per waiting thread, but the lap check must not add
  a query. It MUST reuse what the model already has.
- Rate-limited `readThreadComments` returns an error and the
  change that fixes that path (#998, same file) will decide
  how to surface it. This change MUST NOT change that error
  path. #998's surfacing scope is the whole unknown-stamp
  gap, not just the error path: every trigger that leaves
  the component empty with `ThreadOpen > 0` (a rate-limited
  read, an empty last node, an id that fails validation, a
  non-40-hex head) suppresses drafting with no owner-visible
  signal until #998 lands. That interim residual is accepted
  and recorded under Risks.

Constraints: no new GitHub query, no proto breaking change
(the wire gains only the additive `review_reply_stamp`
field — D6), one file for the stamp plus minimal model
plumbing to carry the data the model already fetched.

## Goals / Non-Goals

**Goals:**

- A draft lapses only when the head commit moves or a
  waiting thread gets a new last comment.
- Labels, CI, reactions, and comments outside waiting threads
  do not change the stamp.
- No additional GitHub cost. Existing
  `readThreadComments` batch is reused.
- One-file change (`replies.go`) plus the smallest model
  field needed to carry waiting-thread last-comment identity
  through `Item`.

**Non-Goals:**

- Changing when a `review_reply` case opens (still needs
  `ThreadOpen > 0` and feedback at `needs you`).
- Changing how approving posts replies (still verifies
  `LastComment` against freshly read threads).
- Handling a rate-limited thread read (#998 owns that).
- Changing `DoneThreads` / `NeedsHumanThreads` / bot
  classification.

## Decisions

### D1: Stamp is head plus waiting-thread last-comment ids

`Item` gains a stamp component derived from the waiting
threads' last comment identity. `BuildPRItem` after
classifying threads collects for each human-opened thread
that waits on me (`!IsResolved && !byBot && lastAuthor !=
me`) the thread's node id and its last comment's stable id
(GraphQL `ID`, Opaque). The component is the sorted
`threadID:lastCommentID` pairs joined with `|`, e.g.
`PR_kw..._T1:IC_kw...|PR_kw..._T2:IC_kw...`; it holds only
the pairs — the head OID is never part of it. When the
threads were not fully read (`ThreadsMore`), the component
carries a `more` marker ahead of the pairs (the component is
`more|T1:IC_1`; the composed `reviewStamp` reads
`HeadOID|more|T1:IC_1`), so a partial read is recorded,
never silent; a later complete read changes the stamp.
`reviewStamp`
composes `HeadOID|waitingComponent` (empty component when
`ThreadOpen == 0` and the read was complete — a `more|`-only
component can still appear on a partial read, but no thread
waits there, so that case never opens a `review_reply` case).

If `ThreadOpen == 0` the stamp is just `HeadOID|`; the case
does not exist so no lap decision is made.

Why sorted thread ids: `BuildPRItem` iterates in GraphQL
order (newest 50 plus older pages prepended); sorting makes
the stamp deterministic across refreshes.

Why last-comment id over body/time: id is immutable and
unique; `createdAt` can collide on fast comments and body
is not stable (edits). `ID` is already returned by
`threadCommentsQuery` once extended (D2). Ids are validated
to exclude the delimiters (`|`, `:`) before joining — GitHub
opaque ids are base64url-shaped — so a foreign id fails
closed as unknown instead of colliding.

Alternative considered: `HeadOID|ThreadOpen|lastUpdatedOfAny
WaitingThread`. Rejected — needs `updatedAt` on the thread,
not fetched, and still coarse if two threads interleave.

### D2: Extend `readThreadComments` to fetch last-comment id

`threadCommentsQuery` today fetches
`comments(first:1){author} last:comments(last:1){author body}`.
Add `id` to the `last` selection. Extend `threadNode.Last.Nodes` to carry `ID`.
No new query, same batch size (50), same cost (one point).

`BuildPRItem` already receives the enriched nodes; it builds
the stamp component there. `replies.go` reads the component
via `it.ReviewReplyStamp` (new `Item` field) instead of
`it.UpdatedAt`.

Alternative considered: compute stamp in `replies.go` by
re-reading GraphQL. Rejected — would double the cost and add
latency to every `reviewCasesLocked` call.

Alternative considered: hash bodies. Rejected — body edits
cause re-draft when not needed; id is precise.

### D3: No new behavior on fetch error

If `readThreadComments` returns an error, `fetchPRSearch`
propagates it and the hub keeps the prior `Item` list or
logs per #998. The stamp for that refresh is not computed;
the prior case (with prior stamp) stays. This change adds no
branch for error — the existing error-return path is kept,
so #998 can change it without conflict. Tests assert the
error path is unchanged.

### D4: Migration of persisted `CaseFacts.Stamp`

`decisions.json` persists `Facts.Stamp` (the prior
`HeadOID|UpdatedAt|ThreadOpen`). On load, the dispatcher
compares `dec.Facts.Stamp` with the freshly computed
`CaseFacts{PRs:[N], Stamp}` via `Facts.equal`. A mismatch
lapses an `escalate` decision; for `review_reply` there is
no persisted decision, only proposal liveness checked via
`reviewCasesLocked`'s `Stamp`. After upgrade, every existing
stamp mismatches once (format change), causing at most one
re-draft per waiting PR. No migration file is needed.

The one-time burst is bounded and visible: the supervisor
scheduler runs one case at a time (`supervisorMaxRunning` is
1) with a per-run timeout, so waiting PRs re-draft serially,
each costing one agent run plus one `prThreads` query,
exactly once. Every migration re-draft files a fresh
proposal note the owner sees. #998's rate-limit backpressure
applies unchanged during the burst.

Rollback: revert the one commit; next refresh restores
`HeadOID|UpdatedAt|ThreadOpen` stamps and again mismatches
once.

### D5: File touch

- `internal/model/threads.go`: `threadCommentsQuery`, `threadNode.Last`.
- `internal/model/item.go`: the `Item.ReviewReplyStamp`
  field declaration (the waiting component).
- `internal/model/pr.go`: `BuildPRItem` computation.
- `internal/dispatch/replies.go`: `reviewStamp` signature and
  body, `reviewCasesLocked` to pass `Item` stamp, and tests.
- `proto/ghhud/v1/hub.proto`, `internal/api/convert.go`, and
  the regenerated clients (`internal/api/gen`,
  `macos/Sources/GHHudKit/Gen`, `android/core/src/main/gen`):
  the additive `Item.review_reply_stamp` wire field (D6).

No change to `internal/model/item.go` ranking (stamp not
ranked) or `supervisor.go` (generic `Facts.equal`); the only
proto change is the additive field D6 records.

### D6: The stamp component crosses the wire

Task 4.2's `make ci` run surfaced what this design missed:
`Item` is the snapshot's wire item, so its new exported field
is API surface. The repo's four-things rule (proto field,
`convert.go` line, round-trip value, `make proto`) applies —
`TestRoundTrip` fills and diffs every exported `Item` field
by reflection, so the change cannot pass CI until the field
survives the wire. The original "no proto change" constraint
assumed the field was hub-internal plumbing; that cannot
hold together with D1's `Item` field. The wire therefore
gains `review_reply_stamp` (field 72), additive per
constitution IV: existing fields keep their meaning, an
older hub's absent field reads as `""`, and clients ignore
it until they use it. The `CaseFacts.stamp` comment in
hub.proto is corrected in this change: the client-regen
cascade D6 originally deferred to already ran for the Item
field, so one more comment-only regen costs nothing.

## Risks / Trade-offs

- **Stale `olderThreads` page not fully read** → `ThreadsMore`
  true and `ThreadOpen` undercounts; the stamp carries the
  `more` marker so the partial read is recorded, never
  silent — draft only from what is known; a later complete
  read changes the stamp and re-drafts. #998 will surface
  the gap to the owner.

- **Unknown stamp suppresses drafting silently (accepted
  residual)** → until #998 lands, a waiting PR whose stamp
  reads unknown keeps its prior draft or gets none, with
  nothing owner-facing to say why; hub logs carry no
  per-refresh signal either — logging every refresh would
  spam, and #998 owns the surface. Until then the component
  is inspectable in the snapshot's `review_reply_stamp`.

- **Last-comment id not returned** (GitHub omits node) →
  error path `GitHub left out thread` triggers; stamp not
  computed. Mitigation: keep error return; lapsed case is
  not created until read succeeds.

- **Thread resolved between refresh and draft** → draft not
  needed; `runReviewCase` handles `len(threads)==0` and
  emits "no review thread waits on you". No change.

- **Commit SHA reuse (force-push to old head)** →
  stamp equals prior if waiting comments unchanged.
  Mitigation: force-push to an old SHA is rare and not a
  user-visible regression; previous `UpdatedAt` would also
  have allowed it if pushed at same second.

- **Stamp string growth** → at most 50 threads * ~40-char ids
  ~ 2k bytes, fine for `CaseFacts` JSON. Mitigation: join
  with `|`; no truncation needed.

## Migration Plan

1. Ship. Owner's hub upgrades; one extra draft per waiting PR.
2. Verify with two manual refreshes: add a label alone —
  no draft; add a comment on a waiting thread — draft.
3. Rollback is a single revert.

## Open Questions

None. The only ambiguity was what "last comment" means when
a thread has multiple comments. The model already defines it
as `Comments(last:1)` and `reviewThread.last()` is
`Comments[len-1]`; this change reuses that definition. Any
change to include more than the last comment would change the
spec and is deferred.
