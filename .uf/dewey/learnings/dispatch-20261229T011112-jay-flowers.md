---
tag: dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-29T01:11:12Z
identity: dispatch-20261229T011112-jay-flowers
tier: draft
as_of: "gh-hud@e9ec121b1b3d516f42b3194ac9a9a6e8e40c3a29"
---

A failure-bookkeeping map whose entries are cleared only by the next attempt of the same key has no end of life for items that leave the plan while down. gh-hud's dispatch.runnersDown (keyed ref|step, written by noteRunner when a pipeline step's runner can't run, deleted only when the same ref|step next succeeds or fails differently) keeps an entry after its item departs — a piece's PR merges, an epic is dropped — because nothing attempts that ref|step again; it survives until restart. The hub alerter hides the staleness (it dedups by ref|step|reason and refs are unique), but the exported RunnersDown() list keeps naming steps whose items no longer exist. When adding such a map, either reconcile it against the current plan on each pass or document the staleness the way the alerter documents its restart re-alert.
