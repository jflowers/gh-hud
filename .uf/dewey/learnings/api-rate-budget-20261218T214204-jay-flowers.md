---
tag: api-rate-budget
author: jay-flowers
category: gotcha
created_at: 2026-12-18T21:42:04Z
identity: api-rate-budget-20261218T214204-jay-flowers
tier: draft
as_of: "gh-hud@a0ba9f0ea31059d164772486f92908c5e69a7611"
---

Adding a connection to a batched per-refresh GraphQL query costs its declared page size even when it returns nothing: GitHub scores a query's rate-limit points from its first/last arguments before execution, not from the data returned. gh-hud's ask query adding reviewRequests(first:30)+timelineItems(last:30) roughly doubled the per-PR score of every read in the pipeline — so a change-detection guard (skip the read when UpdatedAt and head OID are unchanged since the last evaluation) matters more than any single query's shape, and a conditional second-stage fetch for connections only some PRs need (the olderThreads HasPreviousPage pattern) is the in-repo lever.
