---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-17T17:19:43Z
identity: test-quality-20261217T171943-jay-flowers
tier: draft
as_of: "gh-hud@d772b819952fcbdc91ef48c977663954d955d7bd"
---

gh-hud internal/selfrestart PR #462 fixes a polling-loop test flake with a two-hook seam on Options: an unbuffered `ticks` channel replacing the time.Ticker, and a `checked` callback fired after every non-terminating check, alongside the already-injectable Now clock. The test sends one tick, then waits on `checked` (or the result channel), making each poll a synchronous step; settle decisions and test expectations read the same fake clock, so wall-clock measurement — the flake's root cause (a `last = time.Now()` stamp landing ~56ms after the write under -race load on CI) — becomes structurally impossible rather than margin-widened. TestWaitWaitsForTheBinaryToSettle pins the boundary both ways: no restart 299ms after the last change, restart at exactly 300ms, which also distinguishes `<` from `<=` in the settle comparison. Two design points carry the pattern: `checked` must fire after EVERY non-terminating check (a dropped hook deadlocks the test at its ctx timeout — a loud failure, never a false pass), and extracting the loop body into a check closure turns each `continue` into `return "", false` while the ctx-dead-during-Verify arm becomes `return path, true` so a mid-Verify cancel still returns. This is the polling-loop form of the timestamp-rewrite pattern in learning/gh-hud-dispatch-testing-20261214T193107.
