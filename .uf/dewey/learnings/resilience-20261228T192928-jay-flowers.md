---
tag: resilience
author: jay-flowers
category: pattern
created_at: 2026-12-28T19:29:28Z
identity: resilience-20261228T192928-jay-flowers
tier: draft
as_of: "gh-hud@501323b91b6d893a34aa25859510dc8c456d57e1"
---

Lean log judging as io.Writer Scan with 8 MiB line cap prevents memory spike from unbounded logs while preserving verdict fidelity; pruning oldest logs beyond 50 with live-run protection bounds disk without risking active run data loss.
