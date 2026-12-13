---
tag: review-dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-13T13:52:57Z
identity: review-dispatch-20261213T135257-jay-flowers
tier: draft
as_of: "gh-hud@c9a8327f846124ca7557c2182c01921687eb70aa"
evidence:
  - "/tmp/opencode/review-diff-ef35419e-728e-4628-b8d5-72941cd51dd9.patch"
  - ".uf/artifacts/dispatch/ff8c0631-71b2-4c65-a788-5d0a0bb7c4f7.json"
---

In uncommitted-local mode, capture_review_diff assembles tracked changes plus untracked/ignored files under the feature dir only — untracked implementation files elsewhere in the tree are absent from the review diff and its manifest even though they carry part of the change. In gh-hud's #322 cycle, five core files (supervisor_execute.go and its test, case_rerun.go and its test, client_test.go) were untracked and invisible to the dispatch, and iteration 1's council still reviewed their content by reading the workspace. Rule: after capture, diff the manifest's file list against git status --porcelain and name every missing file in the dispatch walkthrough with a one-line pointer, so reviewers read them from the workspace instead of trusting the manifest as the whole change.
