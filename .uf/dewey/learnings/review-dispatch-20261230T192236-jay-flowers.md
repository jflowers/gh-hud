---
tag: review-dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-30T19:22:36Z
identity: review-dispatch-20261230T192236-jay-flowers
tier: draft
as_of: "gh-hud@a08bad0ac7996faa487134cd76befd9cfd6fa40f"
evidence:
  - "session:ses_d38684cd8ffeWsScmJou18zF21"
  - "internal/dispatch/testutil/port.go"
  - "internal/dispatch/herdr_permission_test.go"
---

capture_review_diff in uncommitted-local mode (the stale-fork fallback) assembles tracked changes plus untracked files only under the feature dir — untracked NEW source files elsewhere (e.g. internal/dispatch/testutil/, a new _test.go, a new testdata fixture) are silently absent from the review diff. Before capturing a local review diff, run `git add -N` on the change's untracked files so git diff HEAD includes them; in gh-hud#1104 this gap would have hidden ~1100 lines of the change's core new code (the whole testutil package and the 451-line herdr_permission_test.go) from the council.
