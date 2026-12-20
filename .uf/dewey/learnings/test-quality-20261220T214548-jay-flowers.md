---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-20T21:45:48Z
identity: test-quality-20261220T214548-jay-flowers
tier: draft
as_of: "gh-hud@bb19dea37062a97eaa6ed9e11109ed7df71985dc"
---

In gh-hud's dispatch tests, seeding fullsend runs through the production save (seedRuns → saveFullsendLocked) and asserting through the saved file (savedRuns reading fullsend-runs.json) turns assignment tests into persistence-contract tests: deleting assignFullsendPRs' saveFullsendLocked call leaves the old in-memory reads (d.mu.Lock + d.fullsend) green but fails the file-based ones, because the file keeps what seedRuns wrote. Assert-through-the-file pins the save; assert-through-memory does not. This is the write-side companion to the AutoDispatch-wiring rule (learnings test-coverage-20261214T195248, test-quality-20261217T000755): seed through the production write path and assert through the production read path, and neither direction can silently drop. One guard the shape still wants: the file reader must fail closed on a missing file, or range-loop assertions pass vacuously.
