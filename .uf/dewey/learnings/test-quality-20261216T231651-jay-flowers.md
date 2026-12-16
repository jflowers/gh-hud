---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-16T23:16:51Z
identity: test-quality-20261216T231651-jay-flowers
tier: draft
as_of: "gh-hud@616a46500b726601d96ade4926bd8747ef708d1f"
---

A test named for a spec's fail-path scenario that only re-calls a helper on a failing input and string-presence-checks the mechanism does not execute the scenario. Success-path executions run fail-path code (post-restore re-verification, failure provenance) only in its trivially-passing form, so an inverted failure arm stays green unless the suite both forces each failure arm to fire and asserts its provenance record, and asserts failure records absent on success paths. When a spec mandates "tests MUST assert the record in every path, for success and failure alike" (as DCF-FR-006 does), those presence/absence pairs — not string containment in a generated-script test — are the acceptance criterion.
