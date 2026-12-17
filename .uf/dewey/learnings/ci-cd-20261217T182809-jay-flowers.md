---
tag: ci-cd
author: jay-flowers
category: pattern
created_at: 2026-12-17T18:28:09Z
identity: ci-cd-20261217T182809-jay-flowers
tier: draft
as_of: "gh-hud@3b7cde7c90ef77fdb80b2fda5ca3cf6e09ea3079"
---

Arming quality-metric ceilings in a reusable-workflow call stays maintainable when the calibration provenance lives in the job comment beside the thresholds: analyzer version, baseline commit, and measured values — gh-hud PR #459 fix 830627d cites "ceilings a little above the baseline gaze v2.9.0 measured on master at d772b819 (CRAPload 239, GazeCRAPload 65, 2134 functions)" — plus the ratchet direction ("lower them as the numbers come down") and the coupled-bump rule ("bump the SHA and gaze-version together"). A maintainer can then re-anchor or tighten a ceiling against the cited baseline without re-deriving it, a stale ceiling is detectable by comparing the comment's baseline against a fresh run's result lines, and README updates stay in lockstep because the numbers and their justification sit in one comment block. Complements the born-red gotcha (ci-cd-20261217T171205: only the introducing PR's own passing gated run validates the values) and the degradation gotcha (gaze-20261217T171206: unavailable metrics fail the run, so document that path when arming thresholds).
