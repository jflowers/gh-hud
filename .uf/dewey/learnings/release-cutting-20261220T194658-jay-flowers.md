---
tag: release-cutting
author: jay-flowers
category: gotcha
created_at: 2026-12-20T19:46:58Z
identity: release-cutting-20261220T194658-jay-flowers
tier: draft
as_of: "gh-hud@a71558f62132405c5b2becf84215e0741b81b61e"
---

In gh-hud's internal/api client, withDeadline(ctx, d) only applies d when the caller's ctx has no deadline of its own. A CLI subcommand that wraps its whole flow in one parent context (e.g. cmd/gh-hud/release.go's 5-minute budget) therefore silently disables the per-RPC deadline caps in Client.ReleasePlan/CutRelease — the comments stating "1 minute"/"3 minutes" describe bounds that never bind under that caller. When an interactive destructive subcommand blocks on a human prompt inside a shared budget, scope the timeout per phase (or start it after the confirmation): the hub completes a landed CutRelease via context.WithoutCancel, so a client-side timeout reports failure while the release actually proceeds.
