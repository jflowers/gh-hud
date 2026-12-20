---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-20T20:14:31Z
identity: test-coverage-20261220T201431-jay-flowers
tier: draft
as_of: "gh-hud@b19d613167911f839eb48bced62e9e5d5d862c09"
---

In gh-hud's dispatch tests, a fix that classifies context-deadline cut-offs at two stages (after a read, after a mutation) needs one test per stage, because the package's fakes ignore ctx. Pre-cancelling the context before the call only exercises the first guard — the flow returns before the mutation runs (PR #554's assignFullsendPRs: the cancelled-context leg in TestAssignFullsendPRsFailures exits at the post-prAuthor guard, so the mid-assignMe guard `aerr != nil && ctx.Err() != nil` stayed unreachable and deleting it kept the suite green). The mid-mutation guard needs a fake that cancels inside the mutate call and then returns an error, so the mutation fails with ctx.Err() != nil and the no-try-Counted invariant is pinned at the second stage too.
