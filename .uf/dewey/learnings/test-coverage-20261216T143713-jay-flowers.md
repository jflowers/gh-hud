---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-16T14:37:13Z
identity: test-coverage-20261216T143713-jay-flowers
tier: draft
as_of: "gh-hud@dea963dbcddfdc3affbfe1bbabbb3a76eacf8424"
---

In gh-hud, wire-conversion and scope-predicate coverage is structural or behavioral, not name-based — grepping *_test.go for a function name yields false negatives that read as zero coverage. A HIGH zero-coverage finding on internal/api/convert.go's reviewAskToPB/reviewAskFromPB (PR #358, comment 4947139106) was refuted at the reviewed head: TestRoundTrip (internal/api/convert_test.go) drives every Item field — including the new Item.ReviewAsk — through SnapshotToPB/EventToPB → proto.Marshal/Unmarshal → back via a recursive reflection filler that fills every exported field with distinct non-zero values and names the first differing path on failure; the README documents this contract ('api.TestRoundTrip fails until it have them'). Likewise the InReviewScope asked-branch and TaskConfig.Excludes matrix the finding requested already existed in the same PR as behavioral tests through entry points (TestMarkReadyQueueScope in internal/model/ready_test.go, TestAutoWantsAskedReview in internal/dispatch/dispatch_test.go), plus the pre-existing TestTaskConfigExcludeRepos pinning the Excludes predicate via Covers/AutoFor. Before filing zero-coverage findings in this repo, trace coverage through the round-trip filler and the entry-point behavioral tests; accept the one genuine sliver (no dedicated nil-stays-nil assertion for a new pointer field in TestZeroValuesStayZero) at LOW.
