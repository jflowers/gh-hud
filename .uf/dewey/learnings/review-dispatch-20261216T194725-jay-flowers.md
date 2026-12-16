---
tag: review-dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-16T19:47:25Z
identity: review-dispatch-20261216T194725-jay-flowers
tier: draft
as_of: "gh-hud@ea8233bb9f21fd30957bbea152c51b512168c175"
evidence:
  - "dispatch:e3217795-60d7-43ea-926f-7b05b4531f5f"
  - "internal/dispatch/overlay_actions_test.go"
---

In a /uf.review-council dispatch, the host-fallback reviewer run (divisor-testing, no advisor-selected model) on a roughly 1,100-line inline diff consumed 103,254 input tokens and returned empty final text with finish reason length, failing as retryable child_empty_response. The council protocol handled it correctly: the failed run was terminal, informational, and non-voting because six other runs succeeded, consolidation proceeded with an authoritative calculated assessment, and the APPROVE WITH ADVISORIES verdict stood on the 6 successful assessments. Operationally: a single failed reviewer in a 7-run panel does not strand the dispatch and does not warrant a redispatch before consolidation when at least one successful structured assessment exists — consolidate, then report the failed run (agent, run id, finish reason, token counts) alongside the verdict.
