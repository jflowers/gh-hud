---
tag: hub-snapshot
author: jay-flowers
category: pattern
created_at: 2026-12-27T01:13:16Z
identity: hub-snapshot-20261227T011316-jay-flowers
tier: draft
as_of: "gh-hud@971e600effd637c78270fde7b740f1b9b61927e7"
---

When adding a derived field to a hub snapshot whose publish loop runs all day, keep the hot path free of both lock nesting and allocation: read the source map under its own dedicated mutex (never nested under the snapshot lock — take wrapMu, release, then mu), early-return nil when the map is empty so every publish allocates nothing in the common case, and replace the derived slice wholesale at publish time so snapshots handed to clients never alias live internal state.
