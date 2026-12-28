---
tag: hub-auto-pass
author: jay-flowers
category: gotcha
created_at: 2026-12-28T21:51:49Z
identity: hub-auto-pass-20261228T215149-jay-flowers
tier: draft
as_of: "gh-hud@e140fc3025e24b75976b44f3e2de3d69e4ac4a22"
---

In gh-hud's hub auto pass, a new background pass must choose its failure surface up front. AutoMerge, AutoDispatch and AutoPruneBranches all return messages the hub shows the owner, and AutoPruneBranches retries a failed sweep in 30 minutes; a void-signature pass like SettleTrial (PR #1039) can neither report a failed GitHub batch nor be surfaced by the hub, so failures stay invisible until records land as bulk `unknown` 14 days later. When adding a pass: return notices like its siblings, or log inside the dispatcher — a void method silently narrows Constitution III's failure-visibility guarantee.
