---
tag: alerting
author: jay-flowers
category: pattern
created_at: 2026-12-29T00:20:35Z
identity: alerting-20261229T002035-jay-flowers
tier: draft
as_of: "gh-hud@bc3dbbb1de58cd8b1185042b84630b234ef6ba90"
---

gh-hud alerts once per ref+step+reason for a pipeline step whose runner can't run without persisting any alert state: the dispatcher keeps the last failure per ref|step in an in-memory map (noteRunner), and the hub alerter replaces its dedup set with the current snapshot on each publish, so a step that recovers is forgotten, a recurrence or a changed reason re-alerts, and a hub restart deliberately re-alerts (neither side is seeded, and the alerter's doc comment says so). This shape works because the condition is re-derived on every auto pass; persist dedup state only when restart re-alerts are unacceptable. The row meanwhile shows StageNeedsYou during the retry backoff by overloading autoPaused's hard return with the failure's needsYou flag.
