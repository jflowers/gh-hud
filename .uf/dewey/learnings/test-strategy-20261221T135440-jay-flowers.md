---
tag: test-strategy
author: jay-flowers
category: gotcha
created_at: 2026-12-21T13:54:40Z
identity: test-strategy-20261221T135440-jay-flowers
tier: draft
as_of: "gh-hud@06b0efaa7ad60d0db772fb4935cbb9273303d60e"
---

gh-hud PR #657 (feat/lean-agents, spec-less) repeats the PR #553 pattern: all four core lean paths — launch, reap, judge, PR-verify — shipped table-driven or end-to-end tests, yet the Constitution IV CRITICAL stands because no committed artifact declares per-layer targets; de-facto coverage never substitutes. The granular gaps a strategy artifact would have surfaced are visible in the same diff: the real leanReady auth-refusal branches are stubbed out of every test (lean_test.go stubs the hook in the shared fixture), and the 4h max-run SIGTERM branch is untested even though reapLeanLocked takes a `now time.Time` parameter that makes it cheaply reachable — while CI prints `go tool cover -func` output without a threshold, so both regressions stay green. Review-time remedy unchanged from #553: commit the per-layer matrix naming each path's test and its enforcement gate.
