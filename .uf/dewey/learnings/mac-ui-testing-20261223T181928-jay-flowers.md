---
tag: mac-ui-testing
author: jay-flowers
category: pattern
created_at: 2026-12-23T18:19:28Z
identity: mac-ui-testing-20261223T181928-jay-flowers
tier: draft
as_of: "gh-hud@c31d31c110483d7db8112580c2cfa523771a87ef"
---

In gh-hud's Mac app, a pure decision predicate embedded in PlanCommands (the GHHud view layer) is unreachable by GHHudChecks: HubConnection.snapshot is public private(set) and populated only by discovery, so the checks harness — which constructs Ghhud_V1_Snapshot values directly — can never build the connection the predicate reads. PR #764's stale-action guard (PlanList.cases(snapshot).contains { $0.actions.contains(a) }, the defense against executing a wrong action by a stale index) and agentRow (gating ⌘D Start Agent) both ship uncovered for this reason while their GHHudKit ingredients are checked. Safety predicates over a snapshot belong in GHHudKit as static functions (PlanList/CaseRow), where the harness can pin them; PlanCommands should only call them.
