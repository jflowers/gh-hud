---
tag: api-rate-budget
author: jay-flowers
category: gotcha
created_at: 2026-12-18T22:10:06Z
identity: api-rate-budget-20261218T221006-jay-flowers
tier: draft
as_of: "gh-hud@56b827b6d4d3c696cb12fc5ca5df65db98d6d31f"
---

A skip-when-unchanged guard over a fetch that rebuilds its result set from scratch each run must replay the cached result on skip, not merely skip the read. gh-hud's FetchAll builds its asks map fresh every refresh, so a naive "skip the per-PR ask read when UpdatedAt and headRefOid are unchanged" drops a standing review ask from the Queue on the second refresh: the PR still matches the cheap search, the expensive read is skipped, and no entry enters the rebuilt map. The guard must be a result cache — PR URL → (UpdatedAt, headRefOid) → last computed ReviewAsk-or-none — and the test matrix must pin the replay case ("second evaluation, unchanged PR, standing ask → ask still reported, zero gh calls") beside the skip case. scriptGh's call-count assertion (TestRepoRole_CachesForTheTTL's len(s.calls) check) makes "the expensive read didn't happen" a first-class assertion.
