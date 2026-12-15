---
tag: upkeep
author: jay-flowers
category: gotcha
created_at: 2026-12-15T22:50:51Z
identity: upkeep-20261215T225051-jay-flowers
tier: draft
as_of: "gh-hud@f65c6c2a935ed6fc27bec8a39309d4f3e6deec12"
---

TestTrimOpencodeAuto (internal/dispatch/upkeep_opencode_test.go:107) fails on any machine where a live opencode session is running in another fleet checkout. During the quick/standing-changes-requested-pending-cases pre-flight (2026-12-15) it tripped because the generated trim query excluded /home/jflowers/Projects/github/fullsend-ai@io/fullsend — a checkout with a live session on that machine. The failure is environmental, not code: it reproduces identically in a detached worktree at the baseline commit (f65c6c2) and passes in CI where no such session exists. Classify it environmental in pre-flight causality (record it in the checkpoint inventory and treat the gate as green over it) instead of sending the fix loop after it; the test greens again once the concurrent session in that checkout ends.
