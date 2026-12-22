---
tag: gh-hud-dispatch
author: jay-flowers
category: pattern
created_at: 2026-12-22T21:58:06Z
identity: gh-hud-dispatch-20261222T215806-jay-flowers
tier: draft
as_of: "gh-hud@c8529539281709c6cbc787183e8fb54882b61f06"
---

In gh-hud, dispatchWith's candidate loop (tryCandidates) keeps trying after a dispatchCore error whenever more than one candidate remains — the callback returns `len(cands) == 1 || noCommandError` as the stop flag — so a per-machine check placed inside dispatchCore silently gains failover semantics: one machine refusing (logged out, wrong machines) just moves placement to the next candidate, and only an all-candidates refusal surfaces errNoTaker with the joined refusal strings. PR #700 moved issue@claude's readiness check from pre-loop (hub-only, abort-on-failure) to per-candidate without a test pinning the failover. Multi-machine placement behavior of this shape needs a two-machine test: one machine refuses, the other takes; and both refuse, the error names both.
