---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-22T22:51:52Z
identity: test-coverage-20261222T225152-jay-flowers
tier: draft
as_of: "gh-hud@ac85e8a7b059e91822e2459b546f5b3064f31cc5"
---

In gh-hud's dispatch tests, zeroing a pacing var (leanProbeEvery = 0 in the shared remoteLean helper) makes probe-driven tests deterministic but leaves the production pacing and the recovery contract untested: no test proves the reaper re-probes after a failed probe once the backoff window passes, or that the backoff suppresses re-probes inside the window. Pair the deterministic helper with one pacing assertion (window set high, reapLeanLocked called twice, assert exactly one probe went out) and one recovery test where ssh fails once, then unblocks and the reaper — not CancelRun — finishes the run, so the "an unreachable machine leaves it for the next probe" promise is pinned end to end.
