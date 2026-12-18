---
tag: ci-cd
author: jay-flowers
category: gotcha
created_at: 2026-12-18T13:49:40Z
identity: ci-cd-20261218T134940-jay-flowers
tier: draft
as_of: "gh-hud@4af002be641d25e22f037ce863753e2b5f2a7a08"
---

An auto-rerun workflow gated on workflow_run.conclusion != 'success' plus a per-job "cancelled with no runner" filter cannot distinguish GitHub abandoning a queued job from a human cancelling the run: a manually cancelled master CI run whose macOS leg was still queued matches every gate and gets resurrected, re-running nearly the whole run. The run-level conclusion ('failure' vs 'cancelled') is the only discriminator available — but verify which conclusion the platform actually produces for an unacquired drop before tightening the gate, because a drop can itself yield run-level 'cancelled' and a gate keyed to 'failure' would then fail closed and disable the automation. The run_attempt == 1 gate bounds any resurrection to one per run, so accepting the edge with a documented note is a valid resolution.
