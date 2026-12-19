---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-19T22:04:12Z
identity: test-quality-20261219T220412-jay-flowers
tier: draft
as_of: "gh-hud@3e042bd72a16d529a13abbaee11529c3a0e59033"
---

A per-item loop rewrite whose every test fixture contains exactly one looping item cannot fail under a regression that merges the loop back into the old all-at-once shape. gh-hud PR #507's forcePass (one force tool at a time over the scratch tree, non-stale writes reverted between tools) has only single-force-tool fixtures, so per-tool isolation, cross-tool stale_paths attribution, cross-tool dedup, and the accumulated staleChecked list have no pin. Add a two-item fixture asserting the interleaved command sequence (add → init → diff → revert per tool) and the multi-entry bookkeeping; and when a branch consumes that bookkeeping downstream (fixDrift's StatusCurrent → verifiable(runs, res.StaleChecked)), drive at least one test through the branch with a real looping item rather than calling the seam directly.
