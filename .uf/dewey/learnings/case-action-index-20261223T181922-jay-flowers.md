---
tag: case-action-index
author: jay-flowers
category: pattern
created_at: 2026-12-23T18:19:22Z
identity: case-action-index-20261223T181922-jay-flowers
tier: draft
as_of: "gh-hud@c31d31c110483d7db8112580c2cfa523771a87ef"
---

gh-hud's Mac client maps a hub Decision's action list to buttons by server-side index (ExecuteCaseAction takes case_id plus the action's 0-based index into the decision). When the client doesn't know an action kind (.release, or a newer hub's kind), it drops the button but preserves the hub's index for the ones it does show (enumerated().compactMap over decision.actions keeps i), so a tap always addresses the action the user saw, and PlanPane.run re-validates the action against the current snapshot before executing ("the case changed, so nothing ran"). GHHudChecks pins the contract: an escalation with kinds [release, postComment, noopPush] renders actions with indices [1, 2]. Together with additive proto fields (Case.note = 10, unknown-field skipping in old clients) this makes old clients degrade to old behavior against newer hubs instead of acting on the wrong action.
