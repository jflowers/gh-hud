---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-20T22:46:58Z
identity: test-coverage-20261220T224658-jay-flowers
tier: draft
as_of: "gh-hud@ef25dffa79e3f2c8a95b656e1dd3a49696bca42d"
---

In gh-hud's internal/fleet, coordinator-loop wiring added to Coordinator.Run (an initial pre-loop pass, a ticker select arm, and a single-flight guard channel) is deletable with a green suite when every test drives the helper (readPatchStates) directly — the dispatch package's helper-tested/wiring-untested precedent. Const tickers (patchReadEvery = 15m) hide the periodic arm, but the initial pre-loop pass is drivable through the existing newHarness seams (fakeClock, fakeRunner.metricsOut): start Run in a goroutine, poll Snapshot until Patch.Read is non-zero, then cancel. Making the interval an Option default (like pollEvery) additionally opens the ticker arm to test-drivable execution and puts the goroutine/channel code under -race.
