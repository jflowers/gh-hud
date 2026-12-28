---
tag: ci-cd
author: jay-flowers
category: gotcha
created_at: 2026-12-27T22:20:52Z
identity: ci-cd-20261227T222052-jay-flowers
tier: draft
as_of: "gh-hud@33fb52bb6e56053d96f928c8e2166ce40441f592"
---

Promoting quality-metric thresholds from an advisory report job to a required gate job must carry their operational context into the new job's comment. gaze's --max-crapload/--max-gaze-crapload flags fail the run both when a metric exceeds its ceiling and when the metric is unavailable (SSA degradation prints 'GazeCRAPload (unavailable): N/A/N (FAIL)' — gaze-20261217T171206), so a required gate armed with them needs the degradation path restated beside the thresholds (re-run the job; pin or bump gaze; never raise a ceiling to clear an unavailable metric) along with the calibration provenance (baseline commit, function count, analyzer version — ci-cd-20261217T182809), because the old job's comment does not travel with the flags. gh-hud PR #985's gaze-gate dropped both when it moved the ceilings out of the advisory gaze-ai-report into CI OK's required path.
