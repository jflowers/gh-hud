---
tag: dispatch-rounds
author: jay-flowers
category: gotcha
created_at: 2026-12-16T13:57:41Z
identity: dispatch-rounds-20261216T135741-jay-flowers
tier: draft
as_of: "jflowers/gh-hud@dea963dbcddfdc3affbfe1bbabbb3a76eacf8424"
---

Exempting a gh-hud dispatch task from its max_rounds round limit is bounded only when something consumes the trigger that re-arms it. Asked reviews are safe: the review posts as the hub's own gh login (fullsend-ai is not a bot org, so reviews of others' PRs run as the user), which askCandidate's reviewedAt check observes, so each ask buys exactly one round and only a new mention re-arms it; a run that fails or posts nothing is still stopped by the last-run-failed gate. A round-limit exemption without such a consumption invariant is an unbounded auto-dispatch loop.
