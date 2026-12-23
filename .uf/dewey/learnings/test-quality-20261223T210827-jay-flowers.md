---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-23T21:08:27Z
identity: test-quality-20261223T210827-jay-flowers
tier: draft
as_of: "gh-hud@aed482049f229a85a0421d27d193aef28f31b20e"
---

When a stop/cancel must land in the window between a script writing a state file and forking a child — a window too narrow to hit by sleeping — intercept the tool that writes the file instead of racing: a PATH-prepended wrapper around the real tool (e.g. mv) that runs the real one, then signals $PPID when its argument matches the target path, fires the stop at the earliest moment production could observe the state — deterministically. In gh-hud's internal/lean, TestLauncher_StopBeforeClaudeStarts pins the launcher fork-race stop contract this way, complementing TestScript_StopRightAfterStart's statistical sweep (60 concurrent runs stopped at spread-out microseconds) that covers the rest of the race window. The deterministic hook proves the boundary case; the sweep proves the neighborhood.
