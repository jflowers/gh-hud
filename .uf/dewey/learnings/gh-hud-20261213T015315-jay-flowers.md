---
tag: gh-hud
author: jay-flowers
category: gotcha
created_at: 2026-12-13T01:53:15Z
identity: gh-hud-20261213T015315-jay-flowers
tier: draft
as_of: "jflowers/gh-hud@c9a8327"
evidence:
  - "dewey:internal/dispatch/upkeep_opencode_test.go"
  - "session ran in /home/jflowers/Projects/github/jflowers@gannet/gh-hud on branch 001-supervisor-case-actions"
---

In jflowers/gh-hud, internal/dispatch TestTrimOpencodeAuto (upkeep_opencode_test.go) fails on a pristine HEAD checkout when the test run itself is executing inside a live opencode session: the test enumerates busy checkouts and filters them out of its session-trim queries against the machine's live opencode session database, and ongoing writes from the running agent (its own sessions and child sessions) race the enumeration, so the query "doesn't leave the busy checkout alone". Reproduced identically on clean c9a8327 in a detached /tmp worktree — it is environmental, not change-caused. When a phase checkpoint hits this failure, classify it pre-existing/environmental by rerunning the single test on a pristine HEAD via `git worktree add --detach /tmp/opencode/<name> HEAD` (never stash an in-flight feature tree — untracked generated Android proto files under android/core/src/main/gen block git stash), and exclude it from the change's failure inventory rather than fixing unrelated code.
