---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-16T13:48:47Z
identity: test-coverage-20261216T134847-jay-flowers
tier: draft
as_of: "gh-hud@01864280fbf4756a7218036fb03d9e912e8173ab"
---

When a feature splits detection from action — gh-hud's stall sweep classifies a stall in stallOf and acts in recoverStall — a hand-fed detection unit test plus pass-level tests for only the easy-to-fixture arms leaves the switch's remaining arms and the detector's wiring unguarded, one layer down from the pass-level learning (test-coverage-20261214T195248). TestStallOfRun hand-builds Stage{Reason: reasonRunFailed} instead of deriving it from stageOf, so the exact reason-string contract between stageOf and stallOf (reasonRunFailed/reasonRunUnclear) is never exercised end to end, and recoverStall's stallRun arm (d.Dispatch restart) runs in no test at all. Rule of thumb: for every arm of an autonomous-action switch, one pass-level test through the entry point (AutoDispatch) covering both the retry and its once-only guard — detection-only unit tests don't count.
