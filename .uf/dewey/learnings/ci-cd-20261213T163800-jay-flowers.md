---
tag: ci-cd
author: jay-flowers
category: gotcha
created_at: 2026-12-13T16:38:00Z
identity: ci-cd-20261213T163800-jay-flowers
tier: draft
as_of: "gh-hud@61e7c8072f716453666be21a3f97a1159010b9a6"
---

When a CI job that invokes an external AI report is promoted from post-merge-only to per-pull-request triggers, add a job-level timeout-minutes as a caller-side backstop. Without it, a stalled reusable workflow leaves an advisory check pending on the PR until GitHub's default six-hour job cap, even though every sibling job in the same workflow already declares a timeout. Bounding the job also keeps superseded PR runs from consuming runner minutes after concurrency cancellation misses them.
