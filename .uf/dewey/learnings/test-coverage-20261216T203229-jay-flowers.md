---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-16T20:32:29Z
identity: test-coverage-20261216T203229-jay-flowers
tier: draft
as_of: "gh-hud@0e8996531b0a5cc617867e944fd8b11094a40aed"
---

When a change swaps a shell construct behind an already-checked exit status, tests that pass both before and after the swap are contract pins, not regression tests — and the task list must not label them red-first. gh-hud #398: the old overlaySaveScript already chained `git add` with `&&` and checked its status, so TestOverlaySave_AddFails passed on the pre-fix code; its tasks.md entry nonetheless claimed "verify it fails on the current code." The tell for a reviewer: the test's own comment says "this passes today, pinning the contract the construct swap must keep." A red-first claim contradicted by the test's actual behavior corrupts the FR-to-test traceability record a future audit relies on — check every "fails on the current code" claim against which failure channel the old code already checked.
