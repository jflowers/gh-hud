---
tag: go-testing
author: jay-flowers
category: gotcha
created_at: 2026-12-20T22:57:02Z
identity: go-testing-20261220T225702-jay-flowers
tier: draft
as_of: "gh-hud@4dd2a7aeaf29230ee5c600309bbbd902b641b8a3"
---

In gh-hud's internal/dispatch wrap-up tests, WrapUpRelease's two POSTs (the human-gated release piece and the tracking epic) hit the same REST path repos/<repo>/issues, so failing the epic post while the piece post succeeds requires the wrapGitHub fake's path arm — failOn == path && len(g.posts) > 1 fails the second-and-later POST to a path — while a mutation-name failOn only reaches GraphQL mutations (addSubIssue, addBlockedBy). EnrollEpic exposes no ghREST/ghPost/ghMutate seam inside the wrap-up flow (it only guards owns, ParseRef, and the already-enrolled check), so its failure branch is reachable in a test only by seeding d.epics with the ref the fake's deterministic numbering will produce: posts return 200+next, so the piece is #201 and the epic #202 — pre-seed acme/tool#202 (without a Release, so the busy check stays clear) and EnrollEpic returns "is already enrolled". Pinning the epic-POST-failure and EnrollEpic-failure branches means driving exactly these two seams.
