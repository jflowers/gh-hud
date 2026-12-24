---
tag: wire-contract
author: jay-flowers
category: gotcha
created_at: 2026-12-24T17:44:08Z
identity: wire-contract-20261224T174408-jay-flowers
tier: draft
as_of: "gh-hud@41b80a3fcc77c10442b09bf15160ca0976a3083b"
---

An additive wire field keeps old clients working against a new server, but not the reverse: a client action gated on the new field's presence silently disables against a server that never sends it. In gh-hud the hub outlives binary upgrades (gh-hud serve runs under launchd; installing a new binary does not restart it), so new-client/old-hub is the default post-upgrade state. PR #771's Mac CutPlan.canCut added `ready && !sha.isEmpty` over the new ReleasePlanResponse.sha — but a new hub's `ready` already implies sha non-empty (every passing CI check sets SHA), so the gate only ever fires against old hubs: the Release… button stays disabled with no error until someone restarts the hub. When adding an additive field, gate client actions on the old contract's readiness predicate; treat a missing new field as "fall back to the old path", never as "refuse". The opposite skew (old client → new hub) got the careful fallback; audit both directions.
