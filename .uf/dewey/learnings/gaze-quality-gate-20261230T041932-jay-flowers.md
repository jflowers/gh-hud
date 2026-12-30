---
tag: gaze-quality-gate
author: jay-flowers
category: gotcha
created_at: 2026-12-30T04:19:32Z
identity: gaze-quality-gate-20261230T041932-jay-flowers
tier: draft
as_of: "gh-hud@da45b7fe9a91161f9e774662d72cf2834cb7e1df"
---

gh-hud's CI gaze-gate (CRAP/GazeCRAP thresholds in .gaze.yaml, 15) runs only on pull requests, so every local gate (make ci, the uf.unleash phase checkpoints, the review pre-flight soft gate) can pass while the branch would still fail CI's gaze gate once the PR exists. Replicate it locally before review: generate head coverage with the CI-exact command (go test -race -shuffle=on -coverprofile=coverage.out -covermode=atomic ./...), run `gaze crap ./internal/dispatch --coverprofile=coverage.out --gate-on-change=origin/main`, and for the made-worse verdict CI actually applies, build a detached worktree at the merge-base, generate base coverage there with the same command, and compare per-function CRAP — CI fails only on a function the PR added over the threshold or made worse while over it, so a touched-but-unchanged function at CRAP 30 still passes. CRAP mechanics decide the fix: at ~100% coverage CRAP equals complexity (decompose the function), while at ~0% coverage even complexity 5 yields CRAP 30 (write the missing contract test). In the opsx/read-sessions-from-both-opencode-v1-and review this caught three made-worse functions (judgeSession 28→29, finishRecord 25→27, rereadRecord 16.6→17.3) that the phase gates had missed; decomposition brought them to 11.0/10.0/6.1 and a contract test took resolveTUISession from 30.0 to 5.0 without touching the thresholds.
