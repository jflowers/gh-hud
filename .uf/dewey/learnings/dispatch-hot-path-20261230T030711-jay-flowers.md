---
tag: dispatch-hot-path
author: jay-flowers
category: gotcha
created_at: 2026-12-30T03:07:11Z
identity: dispatch-hot-path-20261230T030711-jay-flowers
tier: draft
as_of: "gh-hud@95dbf7de737dbfad407cd48124a668e31bf68da2"
---

In gh-hud's dispatcher, a by-ref lookup that funnels through approvedEpics()→Epics() deep-clones every enrolled epic (plans, approved snapshots, labels) under the dispatcher mutex on every call. Using such a lookup to fill a per-row display field — notePipeline/notePiecePipeline run once per plan row, and the hub rebuilds the plan on every snapshot, all day — turns what was an O(1) config lookup into O(rows × epics) full-state clone passes per refresh. Pass the already-resolved epic down from the caller (epicRows holds it; piecePR/pieceEpic can return the epic they located), or resolve an approved-epic index once per pass, instead of re-resolving by ref inside the helper.
