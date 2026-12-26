---
tag: review-dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-26T21:28:21Z
identity: review-dispatch-20261226T212821-jay-flowers
tier: draft
as_of: "gh-hud@fc053606b35cf115837dafa2ab0f765748de239a"
evidence:
  - ".uf/artifacts/dispatch/a474332b-d553-4d4c-8baf-a7169ff9a880.json"
  - "Makefile"
---

capture_review_diff auto-includes untracked files only under the feature dir; new untracked source files elsewhere are silently omitted from the review diff. In gh-hud opsx/lean-verify-process-identity the first capture missed 11 new files under internal/dispatch/ (proc*.go plus three new test files, roughly half the change) while including the openspec/ artifacts — the council would have reviewed an incomplete diff. Fix: run `git add -N <source dir>` before capture (the repo's own proto-check idiom), then verify the captured per-file count matches git status --short before dispatching.
