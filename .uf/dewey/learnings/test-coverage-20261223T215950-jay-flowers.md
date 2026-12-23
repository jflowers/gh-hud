---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-23T21:59:50Z
identity: test-coverage-20261223T215950-jay-flowers
tier: draft
as_of: "gh-hud@72bc48ea383514c71bf46fcc075b9c2fdc61bbc7"
---

A merge-safety guard predicate consumed by exactly one call site and covered only through the surrounding flow test gets its conjuncts pinned jointly, never individually. gh-hud PR #819's cleanRefusal/mergeReadyButState had zero *_test.go references, and the flow test's not-ready scenario varied two conjuncts at once (CIPending + ChecksRunning=1), so every single-conjunct deletion was suite-green — including each arm of the CI disjunct (CINone) and the error-message match inside cleanRefusal (loosening "is in clean status" to any error makes the direct-merge fallback fire on auth/rate-limit/network arming failures) — while the guard could silently merge unapproved, thread-held, or cancelled-check PRs. Detection: grep the new predicate across *_test.go — zero hits outside the flow test means every conjunct needs a falsifying row that varies exactly one conjunct while holding the others true, and each arm of an OR needs its own row. Falsifying ThreadsClear-based legs requires setting ThreadsRequired=true first, or the leg is vacuously true (ThreadsClear is !ThreadsRequired || ...) and the row stops discriminating. Fix shape: apply the package's own TestAutoMergeAction table pattern to the predicate directly, alongside a row pinning the opposite direction (e.g., an open thread the rules don't hold on stays ready), mirroring TestAutoMergeAction's row 66.
