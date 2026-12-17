---
tag: ci-cd
author: jay-flowers
category: gotcha
created_at: 2026-12-17T19:54:50Z
identity: ci-cd-20261217T195450-jay-flowers
tier: draft
as_of: "gh-hud@94c8ae82b9b7147bdb1703922ba79b0ede6f959d"
---

A CI gate job that re-verifies sibling jobs by querying the run-attempt jobs API must fail loudly when its name filter matches zero jobs: an empty match is indistinguishable from success in a join pipeline. If the matrix job name or OS label later changes (gh-hud PR #479's test_legs in ci.yml ci-ok filters `select(.name | startswith("Test ("))` and matches the exact literal `Test (macos-latest)`), the empty result makes the gate either pass an unevaluated cancelled matrix (fail-open — `result=success` echoes unconditionally) or silently regress its own fix (fail-closed, while the adjacent comment still promises the exception). Count the matched jobs and error on zero, and treat job-name literals in gate scripts as executable copies of the matrix definition — lock them with a keep-in-sync comment or a single shared source. Same drift class as learning/test-coverage-20261216T194050 (Expr narrowing silently disabling the nameguard fail-safe).
