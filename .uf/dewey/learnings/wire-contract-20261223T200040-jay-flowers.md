---
tag: wire-contract
author: jay-flowers
category: gotcha
created_at: 2026-12-23T20:00:40Z
identity: wire-contract-20261223T200040-jay-flowers
tier: draft
as_of: "gh-hud@947b8e9326d785b7998640339a5afc9bb43e9dc6"
---

In gh-hud, a running hub outlives client upgrades: dashboards attach to a serving hub, `gh-hud serve` runs under launchd, and installing a new binary does not restart the process — so new clients talk to an old hub in the default post-upgrade state, while the Mac app and phone upgrade on their own clocks. Any change to what an RPC field means must therefore be additive (new field, old field keeps its meaning, hub accepts both during skew), never an in-place redefinition. PR #771's CutReleaseRequest.head → plan-SHA redefinition made a new CLI send head="" against an un-restarted hub (the old hub's plan response has no sha, so plan.SHA was empty), refusing every cut with "no head commit: plan the release first", and let a new hub release an old client's stale commit from ship/release/<tag> where the moved-refusal used to guard it. The repo's own precedent is additive: Item.base_branch (field 71, "Clients built before this version ignore base_branch"), ReleasePlanResponse.sha=12/passed_over=13, CutReleaseResponse.ref=5/cleanup_error=6.
