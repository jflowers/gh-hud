---
tag: test-environment
author: jay-flowers
category: gotcha
created_at: 2026-12-15T22:46:09Z
identity: test-environment-20261215T224609-jay-flowers
tier: draft
as_of: "gh-hud@f65c6c2a935ed6fc27bec8a39309d4f3e6deec12"
evidence:
  - "dewey:internal/dispatch/upkeep_opencode_test.go"
  - "dewey:internal/dispatch/upkeep_overlays.go"
  - "session:gh-issue-341"
---

gh-hud's TestTrimOpencodeAuto (internal/dispatch/upkeep_opencode_test.go) fails on a dev box whenever a live herdr agent sits in any directory while the suite runs. busyDirs (upkeep_overlays.go) shells out to the real `herdr agent list` and adds every live agent's cwd to the opencode-trim query's `directory NOT IN (...)` list, so the query excludes both the test's temp busy dir and the real workspace; the test asserts an exact single-entry list (`directory NOT IN ('<busy>')`) and fails with "doesn't leave the busy checkout alone". The failure is environmental, not a regression: it reproduces on a clean tree (stash-verified), and the exact verification command `go test -race -count=1 -shuffle=on ./internal/dispatch/...` passes with herdr hidden from PATH (the code degrades to agents=nil when herdr is unreachable), which is the CI condition — recent master CI reds were runner cancellations (TEST: abandoned), and the last completed run was green. An agent session implementing a change in this workspace is itself such a live agent, so expect this one local failure and prove it pre-existing rather than "fixing" the test.
