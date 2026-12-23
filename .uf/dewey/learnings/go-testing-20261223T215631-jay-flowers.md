---
tag: go-testing
author: jay-flowers
category: pattern
created_at: 2026-12-23T21:56:31Z
identity: go-testing-20261223T215631-jay-flowers
tier: draft
as_of: "gh-hud@f26b1533b2f871125529ce1b0ec9a589bc5d2bf4"
---

In gh-hud's dispatch tests, gating a launch seam (d.listSessions) on an unbuffered channel makes downstream wall-clock assertions one-sided, so they cannot flake false-negative: reserve() registers the ref in d.starting before the gated hook runs (coord.go), and only the test's close(gate) lets the launch leave, so Drain(deadline) must observe the ref at expiry and a select-with-time.After blocking probe can only fire on correct behavior. The residual risk is reduced sensitivity, not flakes — under extreme scheduler load the 100ms probe could theoretically miss a hypothetical fast Drain return (a false pass), never produce a false failure. PR #772's TestDrain_WaitsForLaunchToBeRecorded is the shape; the channel-sync rewrite filed as issue #825 is a stylistic tightening, not a correctness fix. Reviewers should check which side of a timing bound the fixture pins (can the gated operation complete early?) before flagging wall-clock assertions as flake risks.
