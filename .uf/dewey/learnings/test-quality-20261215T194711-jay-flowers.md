---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-15T19:47:11Z
identity: test-quality-20261215T194711-jay-flowers
tier: draft
as_of: "gh-hud@a55bac73b1e3e0297b5ee12b243ecfd92c28e490"
---

In gh-hud's dispatcher, isRound (internal/dispatch/reviewposted.go) decides which runs consume a task's RoundLimit — a review-iteration gate the org constitution's Gatekeeping Integrity clause protects. Regression tests for a narrowly-excluding gate predicate must pin the boundary's negative space too: a failed review run whose Reason differs from noReviewReason must still count as a round. Simulated broadening (isRound returning false for every RunFailed review run) passes the whole suite — TestStageOf's cases and the explain round-limit test only construct noReviewReason or RunOK runs — while silently weakening the anti-ping-pong limit. Pattern: for every "X no longer counts" fix, add the sibling case asserting a Y-shaped run still counts, next to the regression case for X.
