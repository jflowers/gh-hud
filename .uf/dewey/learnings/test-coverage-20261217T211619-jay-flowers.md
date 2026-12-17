---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-17T21:16:19Z
identity: test-coverage-20261217T211619-jay-flowers
tier: draft
as_of: "gh-hud@b039e489551350b13c2d71921bd865d4fa543bb0"
---

In gh-hud's dispatch package, asserting full Stage struct equality (Kind, Task, and Reason) through the public Dispatcher.Stage — not the private stage — transitively pins that the stall sweep leaves a needs-you stop alone. Stage applies stallNote to every StageNeedsYou result, and stallNote appends "; auto retries it once at …" (or "; auto retried it once at …") whenever stallOf classifies the stop as retryable, so any future broadening of stallOf's reason allowlist (reasonRunFailed/reasonRunUnclear in the non-fullsend path, recover.go) breaks the equality immediately. TestNeedsPersonFindingHoldsUntilANewPush's touch leg uses this to guard "no ci agent starts while it holds" for a finding-held PR without touching recover.go; the guard holds for non-fullsend PRs — fullsend-owned PRs take stallOf's separate fixPostsOn branch, which the same assertion does not cover.
