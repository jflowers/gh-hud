---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-15T23:26:29Z
identity: test-quality-20261215T232629-jay-flowers
tier: draft
as_of: "gh-hud@f65c6c2a935ed6fc27bec8a39309d4f3e6deec12"
---

In gh-hud's dispatcher, TestReviewPostedStanding (internal/dispatch/reviewposted_test.go) now pins all five GitHub PullRequestReviewState values against standing()'s switch (internal/dispatch/reviewposted.go): the three enumerated standing states (APPROVED, CHANGES_REQUESTED, COMMENTED) as wantCode 0 and the two implicitly excluded ones (DISMISSED, PENDING) as wantCode 1. The standingAnswer fixture's fixed old submittedAt ("submitted long before any run") is what gives each entry full discriminating power: reviewPosted's posted-since-start path can never fire, so code 0 is reachable only through standing() returning non-nil — removing a state from the switch, or adding PENDING to it, fails exactly the entry that pins it. Pattern: a gate predicate that enumerates a closed enum with no default case needs a table entry for every enum value, and the fixture must make the predicate under test the sole decider of the expected outcome.
