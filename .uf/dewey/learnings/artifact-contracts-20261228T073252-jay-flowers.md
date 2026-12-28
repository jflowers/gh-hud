---
tag: artifact-contracts
author: jay-flowers
category: pattern
created_at: 2026-12-28T07:32:52Z
identity: artifact-contracts-20261228T073252-jay-flowers
tier: draft
as_of: "gh-hud@4999a2f3ac7341e5353111b25a70204fa906d6b5"
---

When a Go renderer is pinned byte-for-byte to another implementation's renderer through a checked-in golden (gh-hud's TestRenderTriage_MatchesToolkit vs the toolkit's renderFeedbackTriageArtifact in .opencode/lib/feedback-replies.ts), commit the regeneration script AND its exact invocation — runtime, working directory, stdout redirect — as a header comment or make target. Without it, the test stays green against a stale golden after the other renderer changes, and the cross-implementation contract drifts undetected until someone reverse-engineers the refresh procedure.
