---
tag: error-handling
author: jay-flowers
category: gotcha
created_at: 2026-12-16T22:09:25Z
identity: error-handling-20261216T220925-jay-flowers
tier: draft
as_of: "gh-hud@43b9139018aa6c16a331460065596be6e521e9ea"
---

A nameguard/refusal test that hand-writes the guarded text instead of deriving it from the production factory (epic.FinishSummary) will mask a deterministic refusal when the factory's footer still contains the banned pattern. Sweeps of own texts must include every production text source, and clean-arm fixtures must be built from the real factory output (shape TestScaffoldTextNeverNamesTool uses) to catch footer regressions.
