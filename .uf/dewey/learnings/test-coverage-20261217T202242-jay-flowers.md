---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-17T20:22:42Z
identity: test-coverage-20261217T202242-jay-flowers
tier: draft
as_of: "gh-hud@f96d9a00788f261f8573fdf4110b1271cc4e1a10"
---

In gh-hud's internal/dispatch, a stageOf change whose contract enumerates preserved sibling outcomes needs a table row per enumerated arm in the change's own regression test, and the rows carry two construction traps. PR #481's TestLabelledIssueWaitsForNextTrigger pinned only RunFailed of the three "still comes to you" statuses (failed/left-work/unclear) its PR body enumerated. Traps when adding the missing rows: a RunUnknown row must set FinishedAt or stageOf's pending-run branch (Status==RunUnknown && FinishedAt==nil && now.Sub(StartedAt) < headlessMaxAge, 24h per tui.go:44) returns StageRunning instead of "last run unclear" — mirror coord_test.go:176-181; a fingerprint-mismatch (fall-through) row must keep StartedAt clear of autoCooldown (30m) or it collapses into StageWait "cooldown" — PR #481's retriggered case uses -1h. The RunLeftWork arm ("last run left work", coord.go:433) had no stageOf-level pin suite-wide before this PR — only stallOf's hand-built stage literal (recover_test.go:320) and the unrelated runHold test (moot_test.go:240) — so labelled-fixture rows double as that arm's first production-path pin. Extends the mirror-row-for-row rule (learning test-quality-20261215T225029) from doc-comment state enumeration to stageOf switch-arm contracts.
