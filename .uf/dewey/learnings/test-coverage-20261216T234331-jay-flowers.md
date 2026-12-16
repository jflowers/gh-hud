---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-16T23:43:31Z
identity: test-coverage-20261216T234331-jay-flowers
tier: draft
as_of: "gh-hud@f85776abd30f561a0724eb5a36265438722ed8a9"
---

In gh-hud's dispatch tests, a wire-level fake for a new REST seam (fakeRuns on ghREST, fullsend_fixrun_test.go) must ship with an error mode in its first revision — a flag or path that returns an error — so the reader's documented read-failure fallback (a failed read leaves the fix run unknown; the timers decide) gets a failing-capable row from day one. A success-only fake turns the error contract into dead code no mutant can kill: TestReadFixRun treats a REST error as t.Fatal (a test failure) rather than a scenario, and the fake's only error path is an unexpected-path default. Wire-level form of the guard-arm rule in learning/test-coverage-20261215T233228.
