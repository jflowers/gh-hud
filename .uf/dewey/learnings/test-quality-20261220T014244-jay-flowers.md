---
tag: test-quality
author: jay-flowers
category: gotcha
created_at: 2026-12-20T01:42:44Z
identity: test-quality-20261220T014244-jay-flowers
tier: draft
as_of: "gh-hud@37933207ef9e964b881bef7adefcac4c59396a51"
---

Fleet rollout ordering contracts (ansible before apply per machine) need an interleaved ordered log in fakeRunner or explicit per-machine sequence assertion; separate count checks let a pre-apply mutant pass with 100% line coverage but 0% sequencing contract coverage.
