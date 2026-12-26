---
tag: review-dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-26T17:50:08Z
identity: review-dispatch-20261226T175008-jay-flowers
tier: draft
as_of: "gh-hud@ed11b34ce7a4af07c71da659de2cc7c81deb169e"
---

When /uf.unleash runs inside a child session (subagent depth already 1), the Task tool refuses to spawn the gaze-reporter agent for the code-review Phase 1b with "Subagent depth limit reached". The deterministic recovery is to run the gaze CLI directly against the changed package with the coverage profile the pre-flight soft gate already produced (gaze crap ./internal/dispatch/ --coverprofile=coverage.out), filtering out the target-inference warnings that flood stderr when a whole-repo profile meets a scoped package analysis. The per-function CRAP/coverage rows are the data reviewers need; gaze report itself needs an external AI adapter and is not required for the informational Phase 1b evidence.
