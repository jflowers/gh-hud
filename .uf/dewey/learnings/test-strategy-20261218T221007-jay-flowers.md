---
tag: test-strategy
author: jay-flowers
category: pattern
created_at: 2026-12-18T22:10:07Z
identity: test-strategy-20261218T221007-jay-flowers
tier: draft
as_of: "gh-hud@56b827b6d4d3c696cb12fc5ca5df65db98d6d31f"
---

Cost-guard logic in fetch wiring belongs in an extracted, table-testable unit, never an inline FetchAll closure. gh-hud's review-ask dedup (askedAbout map + slices.DeleteFunc under mu, feeding two concurrent prSection callbacks) is the only thing keeping overlapping searches from double-reading a PR, but it lives where no scripted test reaches it — the suite's only FetchAll-level test documents itself as live-client-only — so a double-read regression fails no test and -race never executes the lock. Extract the filter into a named function, table-test the overlap and disjoint cases, and pin skips with the scripted gh runner's call count.
