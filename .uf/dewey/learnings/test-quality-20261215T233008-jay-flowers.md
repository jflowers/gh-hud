---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-15T23:30:08Z
identity: test-quality-20261215T233008-jay-flowers
tier: draft
as_of: "gh-hud@f65c6c2a935ed6fc27bec8a39309d4f3e6deec12"
---

An error asserted only as non-empty is a boolean mask over the failure mode. In gh-hud's dispatch, a gateReview's Err string becomes the user-facing StageNeedsYou reason (fullsend_gate.go readGateResult) and outcome.reason becomes the run's FailReason (finish.go rec.FailReason = o.reason) — the string is the product, not a side effect. Pin exact strings in negative-case tests: derive the expectation from the table (fmt.Sprintf("the review posted nothing (verdict %q)", c.verdict) in TestGateVerdictStands, matching fullsend_gate.go:487) or compare against the shared constant (noReviewReason in TestReviewPostedStanding), following TestReadGateResult's and TestCheckReviewPosted's exact-string conventions. A wrong-reason regression — right failure mode, misleading explanation shown to the human — then fails loudly instead of passing green (PR #348, issue #342).
