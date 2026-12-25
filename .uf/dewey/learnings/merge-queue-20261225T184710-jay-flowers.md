---
tag: merge-queue
author: jay-flowers
category: pattern
created_at: 2026-12-25T18:47:10Z
identity: merge-queue-20261225T184710-jay-flowers
tier: draft
as_of: "gh-hud@934cf381a11107d3243675e89e7956d79c3f21e6"
evidence:
  - "dewey:internal/dispatch/automerge.go"
  - "dewey:internal/dispatch/automerge_test.go"
  - "gh-hud#610"
  - "learning/merge-queue-20261220T215940-jay-flowers"
---

In gh-hud internal/dispatch, gating a stacked child's merge on its parent's state (issue #610) had to cover three direct-merge sites, not just the stackedMerge gate the review named: the no-rules stackedMerge path (autoMergeActionFor's RequiredReviews < 1 branch), the rules-bearing approved-and-clean mergeNow at the end of autoMergeActionFor, and AutoMerge's clean-refusal fallback — an arm that GitHub refuses with "is in clean status" falls through to mergeNow, so a fallback left ungated would bypass the parent gate exactly when the child's data was stale. Arming (mergeEnable) and enqueueing (mergeEnqueue) push nothing and stay ungated: GitHub or the queue owns that timing. The gate is stackParentSettled(parent, cfg, humanGate) — parent not in the merge queue, held, human-gated, or draft — fed by stackedOn carrying model.Item values keyed by stackKey instead of branch-name booleans, and stacked returning (parent, ok). mergeTried's once-per-state memo does not strand a gated child: a mergeNone action returns before the state key is recorded, so the parent settling flips the action to mergeNow on the next refresh. Tests pin each conjunct with its own table row (parent queued/held/human-gated/draft) plus an end-to-end queued-parent leg and a clean-refusal fallback test; stubbing stackParentSettled to true fails all three.
