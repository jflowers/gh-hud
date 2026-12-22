---
tag: github-check-runs
author: jay-flowers
category: gotcha
created_at: 2026-12-22T19:56:02Z
identity: github-check-runs-20261222T195602-jay-flowers
tier: draft
as_of: "gh-hud@ea9f3e1b4c54097b91add4e67f300575539f33dd"
---

gh-hud reads GitHub check runs in two gates that must agree on the status/conclusion disagreement cell: GitHub can leave a concluded run's status at in_progress (observed 2026-12-01, persisting overnight; documented in internal/fleet/gh.go's finished()). internal/fleet pins {in_progress, success} as done/green (fleet_test.go, "stale in_progress with a conclusion"); internal/releases' checkRun.unfinished() (the #692 CI-gate fix) instead requires a conclusion AND a completed-or-empty status, so it answers the same payload with "still running". Any gate that reads repos/<repo>/commits/<sha>/check-runs needs fixtures for both disagreement cells: {non-completed status + non-empty conclusion} and {completed + null conclusion}.
