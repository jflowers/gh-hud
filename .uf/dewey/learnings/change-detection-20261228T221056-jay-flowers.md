---
tag: change-detection
author: jay-flowers
category: pattern
created_at: 2026-12-28T22:10:56Z
identity: change-detection-20261228T221056-jay-flowers
tier: draft
as_of: "gh-hud@c3d3101a98535d5906da8424daf67286b394feee"
evidence:
  - "dispatch:b405a47f-1704-4964-8966-4f27b2296e91"
  - "dispatch:0130bb16-88d2-4f81-9917-a4f2e5f4720d"
supersedes: "agent-dispatch-20261228T221052-jay-flowers"
---

Identity-pair stamps beat timestamps for re-run triggers. gh-hud's review-reply draft stamp was HeadOID|UpdatedAt|ThreadOpen: any PR activity (label, CI flip, reaction) bumped UpdatedAt, lapsed the draft, and burned a supervisor agent run plus a GraphQL query for no new signal. Replacing the timestamp with sorted threadID:lastCommentID pairs built from the existing threadCommentsQuery selection (no new GitHub call, per the api-rate-budget guard pattern) lapses only when the watched state truly changes. Three rules made it safe: validate ids against the stamp's delimiters so foreign data fails closed instead of colliding; treat a missing identity as an unknown state that keeps the prior stamp rather than skipping just that pair (a skipped pair leaves the stamp blind to that thread's next comment); and scope the owner-facing surfacing of the unknown state as its own work item up front — the fail-closed hold is correct but silent until that lands (gh-hud #1031/#998).
