---
tag: ab-trials
author: jay-flowers
category: pattern
created_at: 2026-12-22T21:21:58Z
identity: ab-trials-20261222T212158-jay-flowers
tier: draft
as_of: "gh-hud@cf7c0b6e57f710117e7c0db98c199d35e8098eca"
---

gh-hud's ripwire trial (issue #626) assigns A/B arms by FNV-32a over a per-trial salt ("ripwire-trial-1|") plus the item ref: every run on one PR or issue stays in one arm across tasks (review, feedback, re-review), and a future trial redraws arms by changing only the salt. Both arms gate on the same machine probe (prepareRipwire: mise where + workflow-file existence), so a machine lacking the treatment refuses dispatches in either arm and tryCandidates moves to the next machine, keeping the machine population identical across arms. Per-run provenance (arm, ripwire version, legend-seen presence) rides the existing Run record, proto message (fields appended at 32-34), and hud_run JSON additively, so old state and clients stay compatible.
