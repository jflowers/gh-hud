---
tag: dispatch
author: jay-flowers
category: pattern
created_at: 2026-12-27T00:27:13Z
identity: dispatch-20261227T002713-jay-flowers
tier: draft
as_of: "gh-hud@f7dc62b8bafdb8b9b410b1714bae33e079d4fdcb"
evidence:
  - "internal/dispatch/release_wrapup.go"
  - ".uf/artifacts/dispatch/0630be46-c114-4a4a-85a4-6077f370d2ee.json"
---

In gh-hud's dispatcher, retry-safety detection that must precede each of several deterministic-title GitHub writes does not need one paginated open-issue scan per write: one scan collecting matches for every title costs a fraction of the page fetches (two scans of up to 10 pages become one), because the write between scans cannot create a match for a later title — a different title never matches, and non-owner or pull-request entries are filtered anyway. A fresh scan per write is only required when an earlier write in the same attempt could itself create a match for a later title. Observed on the opsx/fix-wrapup-epic-guard-toctou branch (issue #630, 2026-12-26): WrapUpRelease currently scans open issues once for the piece title and again for the epic title; a combined pre-pass was deferred as a non-blocking follow-up because the double scan touches verified retry-safety code.
