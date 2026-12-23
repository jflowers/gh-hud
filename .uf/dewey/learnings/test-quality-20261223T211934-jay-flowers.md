---
tag: test-quality
author: jay-flowers
category: gotcha
created_at: 2026-12-23T21:19:34Z
identity: test-quality-20261223T211934-jay-flowers
tier: draft
as_of: "gh-hud@fa92ff6f9502ea48594a64c04ed581749a79d453"
---

A best-effort enrichment phase inside a shared-deadline pipeline needs its own sub-deadline and a budget-interaction test. gh-hud's readUsage (internal/dispatch/usage.go) walks up to 50 sequential `opencode export` round-trips inside the same 120-second finish context that pane close, the posted-review check, the gate read, and the after-run inspection still need; its only budget controls are maxUsageSessions and ctx.Err() — it stops only once the parent context is already dead. The phase degrades gracefully itself (Partial=true), but the phases after it starve silently, and the test suite pinned the cap (TestReadUsageCap) while every other test ran under context.Background() with instantly-returning stubs — nothing exercised deadline exhaustion or the ordering interaction. Pattern: when a phase reports its own budget degradation, test what happens to the phases that share its budget, and give the phase a sub-deadline so its ceiling is independent of what follows it.
