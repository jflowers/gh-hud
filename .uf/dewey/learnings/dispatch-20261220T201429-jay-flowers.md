---
tag: dispatch
author: jay-flowers
category: pattern
created_at: 2026-12-20T20:14:29Z
identity: dispatch-20261220T201429-jay-flowers
tier: draft
as_of: "gh-hud@b19d613167911f839eb48bced62e9e5d5d862c09"
---

In gh-hud's dispatch package, once-only GitHub side effects are made crash-safe by pairing an idempotent mutation with a persisted handled-marker: assignFullsendPRs (internal/dispatch/assign.go) calls addAssigneesToAssignable — assigning someone already assigned changes nothing — and persists fullsendRun.AssignedPR only after the mutation returns, so a crash between the mutation and saveFullsendLocked re-runs the mutation as a no-op on the next status check and then marks it. The retry state machine classifies errors by persistence: ctx.Err() after a failed mutation counts no try and leaves the run unmarked (transient — the shared one-minute followFullsend deadline), while a GraphQL refusal increments the persisted AssignTries counter to the assignTries=3 cap before the run is marked handled with a single give-up epic note.
