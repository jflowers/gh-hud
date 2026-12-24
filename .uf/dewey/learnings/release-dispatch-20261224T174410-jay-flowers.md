---
tag: release-dispatch
author: jay-flowers
category: pattern
created_at: 2026-12-24T17:44:10Z
identity: release-dispatch-20261224T174410-jay-flowers
tier: draft
as_of: "gh-hud@41b80a3fcc77c10442b09bf15160ca0976a3083b"
---

A bounded walk-back turns one planning RPC into a latency amplifier: gh-hud PR #771's NewPlan walks first-parent to the newest green commit (maxWalk 30, matching gh ship's GH_SHIP_DEPTH), spending ~2+ gh-api REST calls per walked commit (a full check-runs page read plus a parent readCommit, plus an actions/jobs read per cancelled macOS run) — 60-90+ sequential process-spawned calls on a repo with ~30 red recent commits, against a pre-existing 1-minute client deadline that the old ~8-call plan never approached. Size the RPC deadline to the walk's worst case (or log progress server-side, as CutRelease's asked/dispatched lines do but ReleasePlan's silent walk does not), because the failure mode is an opaque deadline-exceeded that reads as a hang, and the call burst risks GitHub secondary rate limits that gh api does not retry.
