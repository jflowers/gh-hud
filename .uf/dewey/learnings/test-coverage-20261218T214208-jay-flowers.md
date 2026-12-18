---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-18T21:42:08Z
identity: test-coverage-20261218T214208-jay-flowers
tier: draft
as_of: "gh-hud@a0ba9f0ea31059d164772486f92908c5e69a7611"
---

A wire test that exercises a gate's accept path should land its reject-path twin in the same PR when the new code path reaches the gate without upstream prefilters. In gh-hud PR #498, review requests deliberately skip askCandidate's MEMBER/OWNER prefilter (the table row "a review request by a non-member" returns true — "the role check decides"), so the REST role lookup is the only thing rejecting a below-triage requester's pending request; TestFetchReviewAsks_ReviewRequest pins triage→accept but no read→reject case, leaving the feature's only known-bad scenario enforced by an untested branch. TestRoleAsks pins the predicate alone — a unit-tested predicate does not cover its wiring. When a table row's comment delegates a safety decision to a later gate ("the role check decides"), that delegation is the signal to add the wire-level reject case for the delegated gate in the same PR.
