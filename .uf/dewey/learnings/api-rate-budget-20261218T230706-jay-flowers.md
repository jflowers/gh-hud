---
tag: api-rate-budget
author: jay-flowers
category: gotcha
created_at: 2026-12-18T23:07:06Z
identity: api-rate-budget-20261218T230706-jay-flowers
tier: draft
as_of: "gh-hud@bc99f5d1bc72a6ce1030bd6ae9133f2ac8cea934"
---

A skip-when-unchanged result cache also freezes the lookup-side validation its evaluation performed. gh-hud's askRead guard (PR URL → (UpdatedAt, headRefOid) → last computed ReviewAsk-or-none, the api-rate-budget fix) replays a stored ask without re-running repoRole, so the asker's role is trusted not for roleTTL (1h) but for as long as the PR's UpdatedAt and head stand still — up to the queue window (48h default) — while the README still documents the 1h bound. When a change-detection guard replays results that embed TTL'd lookups, either give the replay its own TTL or widen the documented trust window to match.
