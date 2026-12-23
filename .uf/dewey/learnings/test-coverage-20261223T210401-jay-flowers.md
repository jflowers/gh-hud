---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-23T21:04:01Z
identity: test-coverage-20261223T210401-jay-flowers
tier: draft
as_of: "gh-hud@fcadad364a4e3525caf56d7a1ef1785d0ffcd35f"
---

A per-run metric copied from an outcome into a persisted record at finish time needs its failed-finish sibling case pinned, not just the success finish. In gh-hud's finishRecord (PR #770's Run.Usage), the copy is exit-code-agnostic and readOutcome runs before the exit code overrides o.code, so failed runs carry usage — but every usage fixture judges as success (judgeSession returns 0 for the clean-transcript shape), so a mutant gating rec.Usage = o.usage on *exitCode == 0 survives the whole suite, silently dropping the failure population from the ripwire trial's arm comparison. The fix is one sibling row (code := 1) asserting the metric survives, next to the success case — the same discipline as the isRound sibling case (learning/test-quality-20261215T194711), extended from gate predicates to metric-carrying records.
