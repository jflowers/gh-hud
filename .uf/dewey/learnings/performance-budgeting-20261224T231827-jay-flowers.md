---
tag: performance-budgeting
author: jay-flowers
category: gotcha
created_at: 2026-12-24T23:18:27Z
identity: performance-budgeting-20261224T231827-jay-flowers
tier: draft
as_of: "gh-hud@986724722eda5670fd3c107cf56382bc2c84b7fb"
---

A fake-API timing harness measures call counts and call shapes, not real latency: budget verdicts extrapolated as counted-calls × pinned-per-call-latency carry the pin as an assumption. Through a subprocess seam (one `gh api` exec per REST call), spawn overhead belongs in the pin too. Label the pinned latencies as assumptions at the decision point — a deadline comment that says "measured" for both the counts and the latencies (gh-hud PR #887's planDeadline) misleads the next auditor about what is evidence.
