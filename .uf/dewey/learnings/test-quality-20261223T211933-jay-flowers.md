---
tag: test-quality
author: jay-flowers
category: gotcha
created_at: 2026-12-23T21:19:33Z
identity: test-quality-20261223T211933-jay-flowers
tier: draft
as_of: "gh-hud@fa92ff6f9502ea48594a64c04ed581749a79d453"
---

Finish-envelope budgeting must be test-locked: when enrichment (usage BFS up to 50 sessions + subagentQuestions up to 12) shares the 120s finish ctx with must-run phases, tests need a deadline-driven Partial assertion and an export-call count assertion, or silently-low Partial token sums corrupt the ripwire trial's median comparison.
