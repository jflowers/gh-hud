---
tag: review-dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-23T21:03:59Z
identity: review-dispatch-20261223T210359-jay-flowers
tier: draft
as_of: "gh-hud@fcadad364a4e3525caf56d7a1ef1785d0ffcd35f"
---

When a Divisor review delivers the diff as a manifest (read_diff_chunk) for a PR, the session's working tree sits at the PR base, not the head — working-tree reads show pre-change code. Verify head-state structure through the diff hunks (their context lines anchor against the base file), and treat working-tree greps that find nothing (e.g. no `RunUsage` in the checked-out generated code) as evidence of base state, not of missing generation. In the gh-hud PR #770 review this nearly misattributed base line numbers as head state; regeneration consistency for generated code is better pinned on the repo's CI gates (gh-hud's `make proto-check` diffs all three generated trees and runs in CI) plus spot-checked sibling surfaces (Swift/Java/Kotlin chunks are small enough to read directly).
