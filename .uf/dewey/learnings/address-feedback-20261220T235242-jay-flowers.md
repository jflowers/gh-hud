---
tag: address-feedback
author: jay-flowers
category: decision
created_at: 2026-12-20T23:52:42Z
identity: address-feedback-20261220T235242-jay-flowers
tier: draft
as_of: "gh-hud@df2cd69f3e5c8df556e10a3a565e2f9f59a25aae"
---

When a reviewer's CRITICAL is a missing process artifact (coverage strategy, tier routing) rather than a product defect, verification is cheap and decisive: check the artifact locations (specs/, openspec/changes/) and the branch pattern against MP-007/MP-008 in-repo before weighing author preference. In gh-hud PR #608 the facts verified — no spec or OpenSpec change covers the ~630-line change and its new wire contract, and the repo demonstrably uses OpenSpec for comparable changes — so Constitution IV's "MUST be resolved before implementation begins" left retroactive capture as the only remediation, making the reviewer's minimal retroactive ask the ACCEPT path. De-facto strong CI and tests mitigate but do not dissolve a MUST. AUTHOR-DECIDES fits SHOULD-level or judgment-call findings, not verifiable MUST violations whose remedy is proportionate.
