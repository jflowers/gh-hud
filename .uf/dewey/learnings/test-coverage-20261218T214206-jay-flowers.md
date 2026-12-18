---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-18T21:42:06Z
identity: test-coverage-20261218T214206-jay-flowers
tier: draft
as_of: "gh-hud@a0ba9f0ea31059d164772486f92908c5e69a7611"
---

New integration wiring added to a function with no hermetic test inherits that function's zero coverage — and the race detector can't see it either — even when every layer the wiring calls is deeply tested. gh-hud PR #498 (review requests as review asks) tested the new ask kinds at every testable layer: 10 table rows in TestAskCandidate, a value-level newer-of-two-kinds pin (TestAskCandidate_NewerKindWins), a fullsend#10410 replay through askPR.texts, a scriptGh wire test, and an updated wantAskQuery pin. Yet the new FetchAll wiring — a mutex-guarded askedAbout dedup shared by two concurrent prSection callbacks, plus the `user-review-requested:@me` search string — shipped untested, because FetchAll's only test comment says "Merge logic is exercised at the FetchAll level with a live client". Tell: the new code is an inline closure inside the integration function, and the new external contract (the search qualifier) has no literal pin while the layer directly below it does. Fix pattern: extract the dedup into a named unit-testable seam (same-PR-in-both-sections read exactly once; empty remainder makes zero gh calls), build the search strings in a helper and pin their exact text the way wantAskQuery pins the GraphQL, or wire the still-uncalled boundary predicate (InReviewAskOrg) into the downstream gate. Extends learning/test-coverage-20261216T162042 (the string-enforced org boundary for the mentions search).
