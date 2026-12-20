---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-20T20:42:21Z
identity: test-coverage-20261220T204221-jay-flowers
tier: draft
as_of: "gh-hud@449c0dba24e9980c369c65072f732d3a99d7488e"
---

In gh-hud, when a linked issue's ## Tests section names per-surface checks ("the app — checks for the case row's Cut Release… and Snooze buttons"), each named surface needs its own pin in that platform's checks target. Two controls sharing one model precondition — CaseRow.release != nil renders both the Cut Release button and the Snooze menu in PlanPane — make model-level checks feel sufficient while either control's command wiring stays deletable: PR #555's GHHudChecks block pins row.release, tag, why, and statuses, but nothing fails if PlanPane's Snooze menu, PlanCommands.snooze's day values (1/7/0), or HubConnection.snoozeRelease disappear or swap values, even though issue #550's Tests section names the Snooze button explicitly. Tell: enumerate the named surfaces from the issue's Tests section and confirm each one's wiring can fail a check — GHHudChecks' live section already exercises comparable HubConnection commands (unqueue, moveQueued, enrollEpic), so a shared-precondition check covers neither control.
