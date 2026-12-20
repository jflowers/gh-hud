---
tag: gh-hud-dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-20T18:58:25Z
identity: gh-hud-dispatch-20261220T185825-jay-flowers-2
tier: draft
as_of: "gh-hud@a71558f62132405c5b2becf84215e0741b81b61e"
---

gh-hud's followFullsend runs trackFullsend under a single one-minute context deadline that every network step in that path shares (advanceFullsend's per-piece issue reads plus, since the self-assign change, assignFullsendPRs' prAuthor and assignMe calls). Adding work to that path must budget against the existing reads: a deadline that lands mid-mutation surfaces as an ordinary error, so any once-only bookkeeping keyed on that mutation (like fullsendRun.AssignedPR) must classify the error as transient or deterministic, or a deadline expiry silently becomes a permanent skip.
