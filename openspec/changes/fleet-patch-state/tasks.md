# Tasks

## 1. Read-failure semantics

- [x] 1.1 Keep the last good read's counts on failure, stamp Read with the attempt, swap the unread concern in (internal/fleet/patchstate.go) — pinned by TestPatchState_ReadFailureKeepsTheLastRead
- [x] 1.2 Mint unknown counts (-1) when the first read fails, summary "unread: <reason>", unread concern listed (internal/fleet/patchstate.go) — pinned by TestPatchState_FirstReadFailureIsUnknown
- [x] 1.3 Pin the summary matrix and the ago buckets, including the unread suffix next to other parts (internal/fleet/patchstate_test.go) — pinned by TestPatchState_SummaryMatrix, TestAgo_Buckets

## 2. Threshold arms

- [x] 2.1 Pin the mac and held seven-day clocks: nothing a minute early, the plural-worded concern on time, clocks surviving a restart, clearing with the condition (internal/fleet/patchstate_test.go) — pinned by TestPatchState_MacAndHeldThresholds

## 3. Surfaces

- [x] 3.1 Pin the fleet view patch row: concern styling in the bad color, summary styling as a comment, truncation of the whole row text at the 86-column bound (internal/ui/fleet_test.go) — pinned by TestFleetViewPatchRow
- [x] 3.2 Carry a machine's patch state and concerns through the rollout fixture across MCP and the CLI (cmd/gh-hud/rollout_test.go) — pinned by TestMCPRolloutProgress, TestRolloutCLI

## 4. Run wiring

- [x] 4.1 Add Options.PatchEvery (0 = the default) and read patch metrics on its cadence inside Run (internal/fleet/fleet.go) — pinned by TestCoordinatorRunReadsPatchStates

## 5. Wire contract

- [x] 5.1 Pin the PatchState proto round-trip, including nil-on-zero-Read for a never-read machine (internal/api/convert_test.go) — pinned by TestFleetPatchStateRoundTrip
- [x] 5.2 Pin hud_status and hud_attention fleet routing of patch state and concerns (cmd/gh-hud/mcp_test.go) — pinned by TestPatchStateInStatusAndAttention

## Workflow follow-up

This change documents shipped work (#259 via PR #608, hardened by
its review feedback). Run /opsx-archive after review merges it.
/uf.finale reads originating_issue from .openspec.yaml — note that
PR #608 already references #259 in its title, so the finale must
not double-close it.
