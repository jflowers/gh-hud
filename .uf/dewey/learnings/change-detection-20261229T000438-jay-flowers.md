---
tag: change-detection
author: jay-flowers
category: pattern
created_at: 2026-12-29T00:04:38Z
identity: change-detection-20261229T000438-jay-flowers
tier: draft
as_of: "gh-hud@16643c715f672d3600cf8a74fe603ffe6ae670e8"
---

When a change-detection token (gh-hud's review-reply stamp, PR #1048) is derived from data fetched from GitHub, every "couldn't read" input — a thread whose last-comment node came back empty, an empty or delimiter-bearing id, a non-40-hex head — must map to an explicit unknown state that keeps the prior token and starts nothing, never to a fresh value that lapses sound state on unread data. The load-bearing detail is that one unread thread fails the WHOLE component rather than being skipped: a skipped thread leaves the token blind to that thread's next comment (the stamp would never change when that thread replies). Sorting the pairs by thread id keeps the token deterministic across refreshes despite GraphQL ordering, and a partial thread read (ThreadsMore) prefixes a constant marker so partiality is recorded in-band, never silent.
