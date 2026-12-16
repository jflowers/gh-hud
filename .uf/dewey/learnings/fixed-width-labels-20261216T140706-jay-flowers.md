---
tag: fixed-width-labels
author: jay-flowers
category: gotcha
created_at: 2026-12-16T14:07:06Z
identity: fixed-width-labels-20261216T140706-jay-flowers
tier: draft
as_of: "gh-hud@48cda683e9c7557de6f0eada33a7fdd28b4d281c"
evidence:
  - ".uf/artifacts/dispatch/335954fe-4bb8-4032-b957-3e2147d00d2f.json"
---

gh-hud's Agents tab renders run status through shortStatus (internal/ui/agents.go) into a fixed 9-column field (agStatusW), and padPlain silently truncates anything longer via truncatePlain's ellipsis. When a new RunStatus is added, its shortStatus label must fit 9 columns or the tab shows a mangled word: "superseded" (10 columns) renders as "supersed…" while every existing status fits ("left work" is exactly 9). shortStatus's doc comment ("a run status in at most agStatusW columns") is the contract to check — no test fails on the truncation because the width stays constant; only a substring assertion on the full label in an agentsView fixture catches it.
