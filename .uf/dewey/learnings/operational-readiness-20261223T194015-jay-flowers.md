---
tag: operational-readiness
author: jay-flowers
category: gotcha
created_at: 2026-12-23T19:40:15Z
identity: operational-readiness-20261223T194015-jay-flowers
tier: draft
as_of: "gh-hud@cb2582556a40a3863703816c83735ce9c78f0769"
---

A best-effort enrichment fan-out added inside an existing fixed-timeout envelope must carry its own sub-budget. gh-hud's readUsage (PR #770) runs up to 49 sequential `opencode export` round-trips inside finishRecord/rereadRecord's shared context.WithTimeout(2*time.Minute). The new loop degrades gracefully on its own (Partial flag, per-iteration ctx check), but when the usage phase eats the budget, every later finish step — pane close, review-posted check, gate result, after-run inspection — runs under an expired context and silently degrades: the new phase's own graceful degradation hides the degradation it inflicts on the unrelated phases sharing the deadline.
