---
tag: goroutine-hygiene
author: jay-flowers
category: gotcha
created_at: 2026-12-30T22:32:22Z
identity: goroutine-hygiene-20261230T223222-jay-flowers
tier: draft
as_of: "gh-hud@736114aea02a0d5c89768b058cbafb758c144aec"
evidence:
  - ".uf/artifacts/dispatch/63c8dddb-f054-4c34-ac32-274d8b3a7a5c.json"
  - "internal/dispatch/v2finish.go"
---

A best-effort cancellation call placed in front of a state transition blocks that transition. In gh-hud's v2finish.go, reapGatedRun runs `d.interruptV2(context.Background(), ...)` to completion before finishRecord, and finishRecord is what clears tuiBusy[k] — so a hung interrupt subprocess pins the busy mark forever, the run never reaps, and the checkout reads busy until the hub restarts. Best-effort subprocess calls that gate a reap or other state transition must carry their own deadline (context.WithTimeout), matching the bound every sibling call in the same path already carries.
