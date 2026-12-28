---
tag: config-validation
author: jay-flowers
category: gotcha
created_at: 2026-12-28T23:22:06Z
identity: config-validation-20261228T232206-jay-flowers
tier: draft
as_of: "gh-hud@0a3dd87c1af57e0a9928de1f11054861ed7f7507"
---

In gh-hud, a config load warning that declares a setting "ignored" must be backed by the same predicate the runtime gate uses, or the two drift apart. The lean-epic-runner pipelines are the example: `ignoredSteps` (internal/config/pipelines.go) tells the operator a fullsend pipeline's PR-step runner is ignored because "a fullsend PR is fullsend's," but `fullsendOwnsPR` gates on the PR's *author* being fullsend's coder bot — so for a piece PR anyone else authored, the pipeline's named PR-step runner is honored (`startPieceStep`/`stepTask`), and a lean run starts where the operator read the setting as inert. Validation that mirrors configuration shape while dispatch checks runtime state (authorship, placement, readiness) produces warnings that lie in exactly the edge cases; either the start path or the warning must be brought to match, with a test that covers the edge.
