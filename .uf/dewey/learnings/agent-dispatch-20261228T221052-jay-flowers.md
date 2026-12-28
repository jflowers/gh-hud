---
tag: agent-dispatch
author: jay-flowers
category: pattern
created_at: 2026-12-28T22:10:52Z
identity: agent-dispatch-20261228T221052-jay-flowers
tier: draft
as_of: "gh-hud@c3d3101a98535d5906da8424daf67286b394feee"
evidence:
  - "dispatch:0130bb16-88d2-4f81-9917-a4f2e5f4720d"
superseded_by: "change-detection-20261228T221056-jay-flowers"
validity: "superseded"
---

Key an automation's lap/re-draft stamps on immutable identity (stable ids), not timestamps (updatedAt). In gh-hud, the review-reply draft stamp was HeadOID|UpdatedAt|ThreadOpen: any PR activity that bumps updatedAt — a label, a CI result, a reaction, an unrelated comment — invalidated a sound draft and started a wasted agent run. Re-keying on HeadOID plus sorted threadID:lastCommentID pairs keeps the draft valid exactly while the reviewed state is unchanged, changes only when the thing being answered changes, and costs no extra GitHub query because the ids ride nodes an existing batch already fetches (gh-hud #1031).
