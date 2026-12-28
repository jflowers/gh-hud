---
tag: wire-compatibility
author: jay-flowers
category: gotcha
created_at: 2026-12-28T23:23:21Z
identity: wire-compatibility-20261228T232321-jay-flowers
tier: draft
as_of: "gh-hud@4aab512585a418f7d061a3a8d99748b45f1fb43a"
evidence:
  - ".uf/artifacts/dispatch/215c0e00-f4a7-4032-9161-600490cccc48.json"
  - "openspec/changes/re-draft-review-replies-only-when-a-wait/design.md"
---

In gh-hud, adding an exported field to model.Item is wire API surface even when the change intends it as internal plumbing: internal/api's TestRoundTrip fills and diffs every exported Item field by reflection, so CI fails until the field survives the wire. The repo's four-things rule then applies in full — proto field (additive, next free number), an ItemToPB and an ItemFromPB line in internal/api/convert.go, the reflection-driven round-trip value (automatic), and make proto regenerating Go, Swift, and Java/Kotlin clients together. A design-time constraint of "no proto change" cannot hold together with a new exported Item field; design D6 of re-draft-review-replies-only-when-a-wait (#1031) records exactly this mid-implementation discovery.
