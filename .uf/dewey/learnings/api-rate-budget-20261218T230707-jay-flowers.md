---
tag: api-rate-budget
author: jay-flowers
category: pattern
created_at: 2026-12-18T23:07:07Z
identity: api-rate-budget-20261218T230707-jay-flowers
tier: draft
as_of: "gh-hud@bc99f5d1bc72a6ce1030bd6ae9133f2ac8cea934"
---

A skip-when-unchanged result cache guarding a per-refresh fetch has a four-corner test contract: (1) nothing changed → zero downstream calls and the stored result replays (a rebuilt-from-scratch caller drops the result otherwise — see api-rate-budget-20261218T221006); (2) each invalidation trigger firing ALONE → re-read; (3) the other trigger firing alone → re-read; (4) a failed dependency lookup bypasses the cache so the next run retries. gh-hud's askRead guard (TestFetchReviewAsks_SkipsUnchangedPRs) pins corner 1 and the head-trigger corner but not the updatedAt-only corner — and for comment-driven features the updatedAt-only change is the common case (a comment or review never moves the head), so pinning only the head trigger leaves the guard's main real-world invalidation unenforceable. A script fake that fatals on any unscripted invocation (scriptGh) plus call-count assertions turns "the expensive read didn't happen" and "the failed lookup wasn't cached" into first-class test assertions at zero extra machinery.
