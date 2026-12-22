---
topic: review-dispatch
tier: draft
compiled_at: 2026-12-22T18:45:48Z
compiled_by: dewey-distill-auto
synthesis_model: gpt-6.2-sol
sources:
  - review-dispatch-20261216T162030-jay-flowers
  - review-dispatch-20261216T194725-jay-flowers
  - review-dispatch-20261220T192946-jay-flowers
  - review-dispatch-20261221T152740-jay-flowers
---

# review-dispatch

## Validate against the PR base, not the working tree

When reviewing stacked gh-hud PRs on `release-*` slice branches, the local working tree can predate the PR’s base, so filesystem reads may miss both the PR’s changes and slices already merged into its base [review-dispatch-20261220T192946-jay-flowers]. Check the diff manifest’s changed-file list first: a file absent from the diff is unchanged between base and head, but its working-tree copy may differ; for a modified file, use the diff’s context lines to verify the base state [review-dispatch-20261220T192946-jay-flowers]. In PR #550, the working tree lacked both slice 1’s `cut.go` and slice 2’s `release_due.go`, even though the PR base already contained slice 1 [review-dispatch-20261220T192946-jay-flowers].

## Verify oversized generated diffs through CI

In manifest-delivered reviews, a `read_diff_chunk` response that exceeds the harness’s roughly 90 KB inline display limit, such as a regenerated `hub.pb.go` chunk, is elided and saved as a single-line JSON record in a tool-output file [review-dispatch-20261216T162030-jay-flowers]. Grep fails on that record with “Ripgrep JSON record exceeded 65536 bytes,” Read truncates the giant line, and Task delegation from a child reviewer session may hit the subagent depth limit [review-dispatch-20261216T162030-jay-flowers]. For oversized generated-code chunks, verify consistency through the CI regeneration gate (`proto-check`) and compilation rather than trying to read the chunk inline [review-dispatch-20261216T162030-jay-flowers].

## Consolidate despite an isolated reviewer failure

In a 7-run `/uf.review-council` panel, one failed reviewer does not warrant redispatch before consolidation if at least one successful structured assessment exists [review-dispatch-20261216T194725-jay-flowers]. Consolidate first, then report the failed run’s agent, run ID, finish reason, and token counts alongside the verdict [review-dispatch-20261216T194725-jay-flowers].

On a roughly 1,100-line inline diff, the host-fallback `divisor-testing` reviewer ran without an advisor-selected model, consumed 103,254 input tokens, and returned no final text with finish reason `length`, resulting in a retryable `child_empty_response` [review-dispatch-20261216T194725-jay-flowers]. The council treated that run as terminal, informational, and non-voting, then used the six successful assessments to produce the authoritative calculated assessment and retain the `APPROVE WITH ADVISORIES` verdict [review-dispatch-20261216T194725-jay-flowers].

## Carry unresolved findings into re-review

When re-reviewing a head that responds to an earlier review, reconcile the full prior finding list—including findings in the review body—against the fix commits and filed issues, then resubmit any findings left unadjudicated [review-dispatch-20261221T152740-jay-flowers]. In gh-hud PR #657, eleven inline MEDIUM findings became tracking issues #663–#673, but the body’s MEDIUM finding about an opaque CLI-failure reason in lean run judging was neither fixed nor filed and would have been lost when the fix commits superseded the prior review [review-dispatch-20261221T152740-jay-flowers].
