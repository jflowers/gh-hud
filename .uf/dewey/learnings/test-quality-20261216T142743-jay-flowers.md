---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-16T14:27:43Z
identity: test-quality-20261216T142743-jay-flowers
tier: draft
as_of: "gh-hud@01864280fbf4756a7218036fb03d9e912e8173ab"
---

In gh-hud's dispatcher, a new multi-arm feature whose arms take autonomous actions (restarting a run, posting /fs-fix) needs a pass-level AutoDispatch-driven test per arm, not per feature: PR #359's stall sweep gave stallFix and stallGate pass-level tests (TestStallSweepFixRetry, TestStallSweepGateStanding/Rerun) but left the stallRun arm with a detection-only test that hand-builds Stage{Reason: reasonRunFailed} and calls stallOf directly — so the stageOf↔stallOf reason contract, the d.Dispatch restart, the recoveries.json record, the pass notice, the stage note, and the once-per-fingerprint guard (distinct from once-per-head: a changed PR state earns a new retry) all ran in no test. The tell a reviewer can use: an arm-level asymmetry against the sibling arms' test shape. This generalizes the wiring rule in learning/test-coverage-20261214T195248 (hand-fed caches leave AutoDispatch wiring unguarded) to action arms and reason-string contracts — a shared constant makes renames compile-safe, but everything between the producer (stageOf) and the matcher (stallOf) — overlays, human gates, outcome-to-reason mapping — is only guarded end-to-end by a pass-level test.
