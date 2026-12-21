---
tag: review-process
author: jay-flowers
category: gotcha
created_at: 2026-12-21T13:54:38Z
identity: review-process-20261221T135438-jay-flowers
tier: draft
as_of: "gh-hud@06b0efaa7ad60d0db772fb4935cbb9273303d60e"
---

A CRITICAL review finding's supporting gate-skip claims should be verified against PR CI state before the author acts on or relays them. On gh-hud PR #657 the review body claimed "gaze was skipped for this review" while the Gaze AI Report check had run and passed on the head commit, and claimed project-declared pre-flight checks were empty (that one was accurate: .uf/preflight.yaml carries checks: []). The core constitutional claim — no coverage-strategy artifact, no coverage ratchet — held; the misstated gaze claim did not change the verdict but would have been relayed inaccurately. Verify gate claims with fetch_pr_checks and the on-disk config before repeating them in a reply.
