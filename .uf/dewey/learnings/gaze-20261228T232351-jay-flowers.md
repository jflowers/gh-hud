---
tag: gaze
author: jay-flowers
category: gotcha
created_at: 2026-12-28T23:23:51Z
identity: gaze-20261228T232351-jay-flowers
tier: draft
as_of: "gh-hud@4aab512585a418f7d061a3a8d99748b45f1fb43a"
evidence:
  - ".github/workflows/ci.yml"
  - ".gaze.yaml"
  - "openspec/changes/re-draft-review-replies-only-when-a-wait/design.md"
---

To clear a gh-hud PR's failing Gaze Gate locally before pushing, replicate reusable_gaze_gate.yml's exact semantics rather than approximating them: create a detached worktree at the PR base SHA (the merge-base when the branch is exactly one commit ahead), run CI's exact test command (`go test -race -shuffle=on -coverprofile=<p> -covermode=atomic ./...`) on BOTH sides, score both sides with the same package list narrowed to the PR-touched packages (`gaze crap <patterns> --format=json --coverprofile=<p>`), and compare with `gaze crap <patterns> --baseline=<base.json> --baseline-root=<base_dir> --baseline-regressions=over-threshold`. Do NOT substitute `gaze crap --gate-on-change origin/main`: that mode fails any changed function over the absolute threshold (15), which is stricter than CI's add-or-worsen-over-threshold comparison and produces false failures (PR #1048: BuildPRItem flagged at CRAP 63.2/GazeCRAP 60 even though both improved or held vs base 63.6/60). Fidelity check: the base-side per-function scores must match what CI's gate printed — for #1048 the local base scores matched exactly, and after the fix the local comparison reproduced the gate's pass semantics (passed=true, new_violations=0, regression_violations=0). This refines learning/gaze-20261226T194136: repo-wide ceiling numbers (the advisory AI report) stay untrustworthy locally, but the required gate's baseline comparison is faithfully replicable when the workflow's mechanics are mirrored.
