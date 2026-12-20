---
tag: fleet-rollout
author: jay-flowers
category: pattern
created_at: 2026-12-20T02:53:50Z
identity: fleet-rollout-20261220T025350-jay-flowers
tier: draft
as_of: "gh-hud@2896e14a9765f5fd73d7d869aa3d974ab73332b6"
---

gh-hud's fleet rollout steps communicate through a last-line verdict protocol: a step's output is judged by its final non-empty line (`fleet-apply: ok/FAIL`, now `fleet-ansible: ok/FAIL` via lastNonEmptyLine). Anything printed after the verdict line, or output with no verdict line at all, fails the machine — parseAnsibleVerdict treats a trailing-noise output as no verdict. Scripts integrated as fleet steps must print their verdict line last and nothing after it; a missing verdict is fail-safe by design (machine failed, rollout paused, machine stays drained).
