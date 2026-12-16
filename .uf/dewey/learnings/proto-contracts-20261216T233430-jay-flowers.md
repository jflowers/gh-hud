---
tag: proto-contracts
author: jay-flowers
category: gotcha
created_at: 2026-12-16T23:34:30Z
identity: proto-contracts-20261216T233430-jay-flowers
tier: draft
as_of: "gh-hud@f85776abd30f561a0724eb5a36265438722ed8a9"
---

make proto-check catches stale generated code after a proto edit, but nothing catches client-side check fixtures pinning response states a hub change makes unreachable. PR #423 narrowed ExplainItemResponse.comments to in-scope commands with an always-met scope rule, yet macos/Sources/GHHudChecks/main.swift:1302 still pins an unmet "[comments.ok-to-test] orgs/repos cover acme/r" rule — server-impossible now, still passing because the fixture feeds the renderer directly. When narrowing an RPC's semantic, grep client fixtures (GHHudChecks main.swift, testdata/clients) for pinned instances of the removed state and either update them or comment that they are synthetic renderer inputs.
