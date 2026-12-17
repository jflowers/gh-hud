---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-17T16:10:08Z
identity: test-coverage-20261217T161008-jay-flowers
tier: draft
as_of: "gh-hud@fb5ec40b5cf13c053acf11f27444106961caba98"
---

In gh-hud's internal/dispatch, a concurrency-bug fix whose mechanism is a new helper (slotFree) needs at least one test driving the production call site (dispatchCore), not only the helper. PR #455's unit tests reserve manually and call slotFree directly, so deleting the dispatchCore wiring (or reordering it before the reserve) keeps the suite green while reinstating the observed oversubscription incident — the helper stays test-referenced, everything compiles. dispatchCore is in-package and returns at the slot refusal before preflight or launch, so a refusal-path wiring test is drivable with existing seams: newTestDispatcher, a local machine (avoids the herdr agent fetch), a seeded live record using PID os.Getpid(), and a d.reserve'd in-flight start. Catching a reserve/slotFree reorder (the liveness inversion where every start in a racing batch counts the others and all refuse) additionally requires a seam to hold one start inside preflight while a second checks. This extends the AutoDispatch wiring rule (learning/test-coverage-20261214T195248) from pass-level reads to coordination fixes whose guarantee lives in call-site ordering.
