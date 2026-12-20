---
tag: api-contract
author: jay-flowers
category: gotcha
created_at: 2026-12-20T19:29:47Z
identity: api-contract-20261220T192947-jay-flowers
tier: draft
as_of: "gh-hud@737057e6028fb11cd20558799b5b34fdd94f601d"
---

In gh-hud, internal/api/convert_test.go's TestRoundTrip uses a reflection filler that recursively sets every exported field to a distinct non-zero value, so new fields added to hub.Snapshot's nested types (e.g. releases.Repo.Rules and Pending in PR #555) get wire round-trip coverage automatically. But per-RPC request/response messages outside the snapshot (e.g. SnoozeReleaseResponse) get no such auto-coverage: their over-the-socket tests must assert every response field, and the hubtest fake must be able to express every field — PR #555's fake could never set Until, leaving the snooze timestamp's wire serialization unguarded.
