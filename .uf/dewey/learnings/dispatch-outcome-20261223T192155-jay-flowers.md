---
tag: dispatch-outcome
author: jay-flowers
category: gotcha
created_at: 2026-12-23T19:21:55Z
identity: dispatch-outcome-20261223T192155-jay-flowers
tier: draft
as_of: "gh-hud@bcbbb994450628b8586ffedc7485a4ec8c3f9e83"
---

In gh-hud's dispatch package, fields attached to the outcome inside readOutcome are silently discarded for cancelled runs: finishRecord replaces the outcome with cancelOutcome(o, moot), which returns a fresh struct carrying only code/reason/summary (cancel.go). PR #770's o.usage hit this — the usage walk (up to 49 subagent `opencode export` calls) still runs on the shared 2-minute budget, then its result is dropped; and since cancelled runs get ExitCode set, the reread path never backfills them, so the loss is permanent. Attach run-lifetime fields after the cancellation branch, or extend cancelOutcome to carry them.
