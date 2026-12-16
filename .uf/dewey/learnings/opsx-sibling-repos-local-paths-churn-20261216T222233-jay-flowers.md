---
tag: opsx-sibling-repos-local-paths-churn
author: jay-flowers
category: gotcha
created_at: 2026-12-16T22:22:33Z
identity: opsx-sibling-repos-local-paths-churn-20261216T222233-jay-flowers
tier: draft
as_of: "gh-hud@ea8233bb9f21fd30957bbea152c51b512168c175"
---

On jflowers@gannet's gh-hud checkout, TestTrimOpencodeAuto in internal/dispatch fails pre-existing: its busy-checkout session query expects a single directory NOT IN entry, but the five sibling workspaces registered in this machine's .uf/sibling-repos.yaml break that expectation. It was verified failing at the clean HEAD baseline (ea8233bb, detached worktree) before any change work, so /uf.unleash phase checkpoints and pre-flight soft gates on this machine must classify it as pre-existing inventory rather than branch-caused failure — it fails identically under go test ./... and go test ./internal/dispatch and is independent of any change's diff. It is the same sibling-workspace registration surface that the sibling-churn change (issue #299) touches, but the test's single-directory assumption fails at the pre-change baseline too.
