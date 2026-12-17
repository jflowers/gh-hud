---
tag: gaze
author: jay-flowers
category: gotcha
created_at: 2026-12-17T17:12:06Z
identity: gaze-20261217T171206-jay-flowers
tier: draft
as_of: "gh-hud@d772b819952fcbdc91ef48c977663954d955d7bd"
---

gaze report's threshold flags (--max-crapload, --max-gaze-crapload, --min-contract-coverage) fail the run when the gated metric is unavailable, not only when it exceeds the ceiling: gaze's own CI printed 'GazeCRAPload (unavailable): N/A/6 (FAIL)' after SSA degradation made GazeCRAP unavailable, using the same result-line code path as a normal 'GazeCRAPload: 65/25 (FAIL)'. Comparison semantics are 'fail if metric exceeds N' (239/240 passes; 240 would fail), so headroom is measured in whole points. Setting a ceiling therefore arms a false-red failure mode on analysis degradation — a red check on unchanged code indistinguishable from a quality regression — and callers arming these thresholds should document the degradation path in the job comment alongside the secret-absent skip path.
