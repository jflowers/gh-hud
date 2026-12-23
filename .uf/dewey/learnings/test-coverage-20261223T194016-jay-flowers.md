---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-23T19:40:16Z
identity: test-coverage-20261223T194016-jay-flowers
tier: draft
as_of: "gh-hud@cb2582556a40a3863703816c83735ce9c78f0769"
---

In gh-hud's internal/api, extending the reflection filler (convert_test.go) with a new kind case — PR #770 added Float64 for RunUsage.Cost — keeps TestRoundTrip green for populated values but pins only that case: the filler always allocs pointers, so an optional field's nil-seam stays unpinned. The file's own precedent is TestZeroValuesStayZero's ReviewAsk assertions (convert_test.go:198-213, "the reflection filler always allocs pointers, so this is the seam that catches a conversion inventing an ask on the way back"): every optional pointer added to a wire-converted struct needs an explicit nil-stays-nil assertion there. PR #770 added Run.Usage without one, leaving a nil-inversion in runUsageFromPB deletion-green.
