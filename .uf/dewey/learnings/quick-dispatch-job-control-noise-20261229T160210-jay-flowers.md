---
tag: quick-dispatch-job-control-noise
author: jay-flowers
category: pattern
created_at: 2026-12-29T16:02:10Z
identity: quick-dispatch-job-control-noise-20261229T160210-jay-flowers
tier: draft
as_of: "gh-hud@34d68fa0d75a0551be7651de65e0c516a7b92b26"
evidence:
  - "internal/dispatch/decision_log_test.go"
  - "internal/dispatch/race_test.go"
  - "internal/dispatch/norace_test.go"
  - "gh-hud#1085"
---

Gating wall-clock test assertions under the race detector with a build-tagged const pair: `go test -race` inflates wall-clock timings (SC-004's 2s decision-log budget ran 2.40-2.84s under -race on macOS CI but ~0.40s without), so a fixed-deadline assertion becomes CI flakiness. Instead of skipping the whole test, keep every check that still means something (result matching, the 40MB heap limit) and gate only the timing assertion with `&& !raceEnabled`, where raceEnabled is a tiny const defined twice under `//go:build race` (race_test.go) and `//go:build !race` (norace_test.go). The test still runs and counts toward coverage in -race CI, and the 2s budget is still enforced in non-race runs. Reviewer advisory worth remembering: this leaves the wall-clock criterion unverified in a race-only CI matrix — schedule a non-race timing check somewhere if the budget is a real contract.
