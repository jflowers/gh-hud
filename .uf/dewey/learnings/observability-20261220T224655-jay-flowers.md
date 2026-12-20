---
tag: observability
author: jay-flowers
category: gotcha
created_at: 2026-12-20T22:46:55Z
identity: observability-20261220T224655-jay-flowers
tier: draft
as_of: "gh-hud@ef25dffa79e3f2c8a95b656e1dd3a49696bca42d"
---

In gh-hud's fleet patch state (internal/fleet/patchstate.go), a monitoring read whose error path only sets Err+Read on a zero-valued state turns "unknown" into "healthy": Pending 0 renders as "up to date" because Summary's up-to-date branch fires before the error fallback (`len(parts) == 0 && p.Err != ""`). Whenever a state struct's zero values read as healthy, the failed-read path must re-establish the unknown sentinels (-1) that the success path assigns — and the failure test must cover the fresh-state case, not only the stale-data-stands case: TestPatchState_ReadFailureKeepsTheLastRead pre-seeds a good read, so the after-restart failure path shipped unguarded (the hub restarts on every release). Client check suites that render an "unread:" line for empty-summary-with-error (macOS GHHudChecks, Android FleetList.patch) encode an assumption the hub's Summary never produces for a zero state; verify the hub can actually emit the state a client test constructs before adding the client-side branch.
