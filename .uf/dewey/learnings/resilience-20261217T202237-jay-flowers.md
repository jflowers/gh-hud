---
tag: resilience
author: jay-flowers
category: gotcha
created_at: 2026-12-17T20:22:37Z
identity: resilience-20261217T202237-jay-flowers
tier: draft
as_of: "gh-hud@f96d9a00788f261f8573fdf4110b1271cc4e1a10"
---

In gh-hud's dispatch stageOf, a by_label scheduled issue (e.g., weekly dewey-distill) that completed successfully now returns StageWait with reasonAwaitsTrigger instead of StageNeedsYou. The wait is indefinite and intentionally excluded from the stall sweep's retry reasons (stallOf only retries reasonRunFailed/reasonRunUnclear). If the external scheduler (GitHub workflow) stops commenting/updating the issue, the issue stays in wait forever with no self-healing timeout — fingerprint is UpdatedAt.Unix() second granularity, so a retrigger within the same second also would not advance. Pattern: for indefinite waits on external triggers, consider a staleness timeout or dashboard surfacing to avoid silent workflow death.
