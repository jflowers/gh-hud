---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-23T21:25:51Z
identity: test-coverage-20261223T212551-jay-flowers
tier: draft
as_of: "gh-hud@bdbb9bf34401f7f728a22d8982c1ade754f1782f"
---

In gh-hud's internal/dispatch, a refusal-retry fallback bolted onto an existing action loop (PR fix/chore-merge-same-pass: cleanRefusal plus mergeReadyButState gating a second applyMerge) needs its coverage enumerated in two dimensions the primary flow test does not provide: the action fan-out the fallback can select (mergeNow vs mergeEnqueue on a merge-queue branch) and each guard conjunct falsified individually. One not-ready scenario that sets CI=CIPending and ChecksRunning=1 together pins only the conjunction — deleting either condition from the guard leaves the suite green — and the ThreadsClear, CancelledChecks, and ReviewDecision legs also stay green when deleted because no scenario falsifies them alone. A table-driven row per conjunct on the pure predicate, in TestAutoMergeAction's shape, is the cheap pin. Extends the consumer-sweep rule (learning/test-coverage-20261223T181927-jay-flowers) from enumerating a switch's branches to falsifying a gating predicate's conjuncts one at a time.
