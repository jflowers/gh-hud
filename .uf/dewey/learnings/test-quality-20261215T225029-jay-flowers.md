---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-15T22:50:29Z
identity: test-quality-20261215T225029-jay-flowers
tier: draft
as_of: "gh-hud@f65c6c2a935ed6fc27bec8a39309d4f3e6deec12"
---

In gh-hud's dispatch package, a predicate's doc comment doubles as its coverage contract. standing() (internal/dispatch/reviewposted.go) promises "a dismissed or pending review doesn't stand", yet TestReviewPostedStanding's table asserted only DISMISSED — PENDING stayed green and unasserted until issue #340's fix added the row (quick/standing-changes-requested-pending-cases). When a doc comment enumerates the states a switch includes or excludes, mirror it row-for-row in the table test: every named state, in-switch and fall-through, gets its own named case, so a later switch edit (adding PENDING to the standing states, dropping CHANGES_REQUESTED) fails a named subtest instead of silently shifting which review runs count as posted.
