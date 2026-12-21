---
tag: operability
author: jay-flowers
category: gotcha
created_at: 2026-12-21T12:47:17Z
identity: operability-20261221T124717-jay-flowers
tier: draft
as_of: "gh-hud@061025f7f37dcddeae45f2d30f4ccaefd8752b17"
---

When a server detaches a destructive operation from the caller's context (gh-hud's CutRelease runs under context.WithoutCancel with its own 2-minute budget so it survives a client that goes away), the client must not report its own timeout as plain failure: an operator who spends the caller's 5-minute budget at the y/N prompt sees "context deadline exceeded" and exit 1 while the release actually dispatches. Scope the operation's deadline to the operation — start it after the human answers — and on a deadline error for a detached operation, say it may still be running and point at where to look. Beware deadline helpers like withDeadline(ctx, d) that defer to an existing caller deadline: a CLI that wraps prompt plus RPCs in one parent budget silently disables the per-RPC caps its own client comments describe ("1 minute", "3 minutes"), so the documented bounds never bind for that caller.
