---
tag: gaze
author: jay-flowers
category: gotcha
created_at: 2026-12-29T19:39:41Z
identity: gaze-20261229T193941-jay-flowers
tier: draft
as_of: "gh-hud@824c7974c8ce04f1e40f72703fafd30b805520e8"
evidence:
  - "internal/toolkit/rollout_test.go"
  - "internal/toolkit/rollout.go"
  - "/tmp/opencode/gaze-gate-final.json"
  - "/tmp/opencode/gaze-base-v2110.json"
---

In gh-hud (branch opsx/track-an-epic-to-its-outcome-not-just-it), the pre-flight gaze gate flagged a new function toolkit.RolloutDone at 50% contract coverage (GazeCRAP 22.5, over the 15 threshold in .gaze.yaml) even though every line and both branches were tested: the test asserted both return values through one compound condition (if done != tc.done || note != tc.note), and gaze's contract mapper only credits assertions it can tie directly to a single return position, so the second value (the note string) looked unasserted. Splitting the compound assertion into two statements took contract coverage to 100% and GazeCRAP to 10 without touching production code. Companion gotcha: the gaze binary on PATH can be a dev build ("gaze version dev, commit none") that lacks the --baseline-regressions flag CI's reusable gaze gate uses; to predict CI faithfully, install the release the gate pins (go install github.com/unbound-force/gaze/v2/cmd/gaze@v2.11.0 — note the /v2 module path) and run it with CI's exact flags (--baseline-regressions=over-threshold; fail on new_functions[].status == "new_violation" and scores[].violation == true; thresholds CRAP > 15 and GazeCRAP > 15, strictly greater — a function at exactly 15.0 passes).
