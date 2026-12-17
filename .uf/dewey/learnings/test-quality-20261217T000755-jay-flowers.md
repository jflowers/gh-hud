---
tag: test-quality
author: jay-flowers
category: gotcha
created_at: 2026-12-17T00:07:55Z
identity: test-quality-20261217T000755-jay-flowers
tier: draft
as_of: "gh-hud@9abcadb5f7b43b1b8fd26934db980104fdca3d57"
---

In gh-hud's internal/dispatch, a pass-level AutoDispatch test still bypasses a per-pass reader when it seeds a FINAL cache state: readFixRuns skips any post whose fixRunOf(...).final() is true, so TestStallSweepFixRun's AutoDispatch-driven subtests — seeded fixRunFailed/fixRunDone/fixRunNone — never perform the read and stay green when the wiring call (dispatch.go:1344, the only production writer of fixRunsSeen) is deleted. This sharpens the AutoDispatch-wiring rule already recorded in learnings test-coverage-20261214T195248 (readFullsendReviews/fsReviews) and test-quality-20261216T142743 (stall-sweep arms): the pass-level test must leave the seeded state absent or non-final (or assert the counting stub's recorded paths), so the reader actually runs through the production call. Two tells for reviewers: (1) the PR added a defensive ghREST stub to newTestDispatcher keeping old tests hermetic, but a defensive stub proves isolation, not wiring — no test asserts the stub was asked; (2) an AutoDispatch-driven test whose assertion also passes against directly-seeded state is not a wiring test.
