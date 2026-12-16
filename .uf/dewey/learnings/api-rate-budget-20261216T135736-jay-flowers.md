---
tag: api-rate-budget
author: jay-flowers
category: pattern
created_at: 2026-12-16T13:57:36Z
identity: api-rate-budget-20261216T135736-jay-flowers
tier: draft
as_of: "jflowers/gh-hud@dea963dbcddfdc3affbfe1bbabbb3a76eacf8424"
---

In gh-hud's FetchAll, a section that reads PR conversation trees (comments/reviews) per refresh needs a change-detection guard. The hub refreshes every RefreshSecs (default 120s); GitHub charges ~1 GraphQL point per returned node against a 5,000/hour user-token budget; and a comments(last:30)+reviews(last:30) read returns ~50-150 nodes per agent-heavy PR — 50-100x a search-page row (a 15-PR page is ~17 points). Skip the per-PR read when the PR's UpdatedAt and head OID are unchanged since the last evaluation (a new mention, comment or review bumps `updated`, so the ask can only change then). olderThreads (request only when HasPreviousPage) and repoRole (1h TTL) are the in-repo guard patterns; the dispatcher's once-per-head skip for readFullsendReviews is the same lesson on the dispatch side.
