# Tasks

## 1. Model plumbing — carry waiting-thread last-comment ids

- [x] 1.1 Extend `threadCommentsQuery` in
  `internal/model/threads.go` to fetch `id` on
  `last: comments(last: 1)` and add `ID string`
  to `threadNode.Last.Nodes` — verify
  `go vet ./internal/model` passes
- [x] 1.2 Add `ReviewReplyStamp string` to `model.Item` in
  `internal/model/item.go` (doc comment: the waiting
  component — sorted `threadID:lastCommentID` pairs joined
  by `|`, empty when no waiting thread; it never contains
  the head OID, which `reviewStamp` in dispatch adds) —
  verify `go vet ./internal/model` passes
- [x] 1.3 Compute the stamp in `BuildPRItem` in
  `internal/model/pr.go` after the thread-classification loop:
  for each human-opened thread waiting on me collect
  `ID + ":" + Last.Nodes[0].ID` — validating first that
  neither id contains `|` or `:` — sort by thread `ID`,
  join the pairs with `|` into `it.ReviewReplyStamp` (the
  component only — the head is never part of it;
  `reviewStamp` adds `HeadOID|`); when `it.ThreadsMore` is
  true and the component is not unknown, prefix it with
  `more|` so a partial read is recorded;
  never index a waiting thread whose `Last.Nodes` is empty or
  whose last-comment `ID` is empty, nor one whose ids fail
  the delimiter check — leave
  `it.ReviewReplyStamp` empty so the stamp reads as unknown
  (`ThreadOpen > 0`, empty component) and dispatch keeps the
  prior stamp, mirroring `readThreadComments`' fail-closed
  path — verify `go test ./internal/model -run TestBuildPRItem`
  (existing) still passes and a new case covers the guard

## 2. Dispatch stamp — use head + waiting last-comments

- [x] 2.1 Rewrite `reviewStamp` in
  `internal/dispatch/replies.go` to return
  `it.HeadOID + "|" + it.ReviewReplyStamp` (no `UpdatedAt`,
  no `ThreadOpen`); keep signature `func reviewStamp(Item)
  string` — verify `go vet ./internal/dispatch` passes
- [x] 2.2 Update `reviewCasesLocked` in
  `internal/dispatch/replies.go` to read `it.ReviewReplyStamp`
  instead of computing from `UpdatedAt`; no new query; a PR
  with `ThreadOpen > 0` but an empty stamp component, or
  whose `HeadOID` is not 40 hex characters, reads as
  unknown — keep any prior case's stamp, open no new case,
  start no new run — verify
  existing `go test ./internal/dispatch -run TestReviewCases`
  passes or is updated to match new stamp
- [x] 2.3 Keep `internal/model/threads.go:readThreadComments`
  error return unchanged (rate-limited path owned by #998);
  add a comment near `reviewStamp` citing #998 delegation —
  verify `grep -n "998" internal/dispatch/replies.go` finds
  the note

## 3. Verification — stamp lapses only on head or waiting comment

- [x] 3.1 Unit test `internal/model/pr_test.go` (new): given a
  `prNode` with two waiting threads `T1:IC_1`, `T2:IC_2`,
  assert `BuildPRItem(...).ReviewReplyStamp == "T1:IC_1|T2:IC_2"`,
  that a label-only change yields the same stamp, and that a
  `ThreadsMore` PR prefixes the component with `more|`
  (FR-001, FR-002) — verify `go test ./internal/model -run
  TestReviewReplyStamp -count=1` passes
- [x] 3.2 Unit test `internal/dispatch/replies_test.go` (new or
  extended): given pending draft at `abc|T1:IC_1`, a refresh
  that bumps `UpdatedAt` and `Labels` but keeps head and
  `T1:IC_1` MUST NOT change stamp or start a new run;
  adding a reaction or an unrelated issue comment also keeps
  stamp (FR-002) — verify `go test ./internal/dispatch -run
  TestReviewStamp_IgnoresLabelsAndCI -count=1` passes
- [x] 3.3 Unit test `internal/dispatch/replies_test.go`: head
  `abc`→`def` changes stamp and lapses draft; new comment
  `IC_1`→`IC_2` in `T1` changes stamp and lapses draft;
  owner reply removes `T1` from stamp and closes case when
  no waiting thread remains; new waiting `T2:IC_9` grows stamp
  (FR-003, FR-004) — verify dedicated tests pass
- [x] 3.4 Unit test `internal/dispatch/replies_test.go`:
  `readThreadComments` error leaves stamp as before and does
  not start a draft (FR-005) — verify test stubs the error
  and asserts no new run
- [x] 3.5 Remove any assertion that `reviewStamp` contains
  `UpdatedAt` or `ThreadOpen`; ensure `internal/dispatch`
  tests that checked old format are updated — verify full
  package tests pass: `go test -race ./internal/dispatch
  ./internal/model`
- [x] 3.6 Unit test `internal/dispatch/replies_test.go` (D4
  migration): a pending draft whose `Facts.Stamp` is the old
  `HeadOID|UpdatedAt|ThreadOpen` format lapses on the first
  refresh after upgrade and re-drafts exactly once; a second
  refresh at the same new state holds off — verify
  `go test ./internal/dispatch -run TestReviewStampMigration
  -count=1` passes

## 4. Docs and final checks

- [x] 4.1 Update `README.md`'s "When it lapses" bullet in
  the Drafted review replies section: a draft holds for the
  PR's head and the last comments of its threads waiting on
  you (drop "its updated time"); add a `CHANGELOG.md`
  `[Unreleased]` entry describing the new stamp; ensure epic
  #1029 body is untouched (progress stays in the comment
  between `epic:status` markers) — verify
  `grep -R "epic:status" .` shows no edit to epic body in
  this branch
- [x] 4.2 Run `make ci` (tidy, proto-check, lint, test, vuln)
  locally and fix any failures introduced by this change —
  verify `make ci` exits 0

## Workflow follow-up

- Archive the change after review requirements are satisfied.
