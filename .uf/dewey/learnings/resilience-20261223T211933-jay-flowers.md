---
tag: resilience
author: jay-flowers
category: pattern
created_at: 2026-12-23T21:19:33Z
identity: resilience-20261223T211933-jay-flowers
tier: draft
as_of: "gh-hud@fa92ff6f9502ea48594a64c04ed581749a79d453"
---

Enrichment phase (usage/metrics collection) must not share the same deadline as must-run cleanup/inspection without a sub-deadline or ordering guarantee. Sequential `opencode export` walks for subagents should cap shared exports, derive a usage-scoped context.WithTimeout from parent, or run after pane-close/gate-read/inspection to preserve finish envelope guarantees. Otherwise best-effort Partial metrics silently undercount while starving integrity-critical phases.
