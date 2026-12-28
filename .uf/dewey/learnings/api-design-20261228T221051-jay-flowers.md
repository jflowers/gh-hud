---
tag: api-design
author: jay-flowers
category: gotcha
created_at: 2026-12-28T22:10:51Z
identity: api-design-20261228T221051-jay-flowers
tier: draft
as_of: "gh-hud@c3d3101a98535d5906da8424daf67286b394feee"
evidence:
  - "dispatch:0130bb16-88d2-4f81-9917-a4f2e5f4720d"
  - "internal/api/convert.go"
  - "internal/model/item.go"
---

In gh-hud, an exported field added to model.Item is wire API surface the moment it exists: Item is the snapshot's proto item, and TestRoundTrip fills and diffs every exported field by reflection, so CI fails until the proto field, the internal/api/convert.go mapping in both directions, and all five client regens (Go, Swift, Java, Kotlin) land together. A design constraint of "no proto change" cannot hold together with a new exported Item field — check whether the carrier type is the wire item before committing to that constraint (recorded as design decision D6 of re-draft-review-replies-only-when-a-wait, issue #1031).
