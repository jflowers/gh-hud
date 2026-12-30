---
tag: testing-patterns
author: jay-flowers
category: pattern
created_at: 2026-12-30T04:19:06Z
identity: testing-patterns-20261230T041906-jay-flowers
tier: draft
as_of: "gh-hud@da45b7fe9a91161f9e774662d72cf2834cb7e1df"
---

Version-dispatched parsing (design D1) with fail-closed on unknown shape keeps v1/v2 decoders isolated — parseExport and exportDiscriminators return errUnknownShape instead of guessing, and both judgeSession and RunUsage.add go through the same decoder so outcome and usage sums never diverge. Pinning fixtures via testdata/pin.json SHA256 and asserting exact model/summary/children/drops in TestV2EndToEnd locks the composed path, not just pieces.
