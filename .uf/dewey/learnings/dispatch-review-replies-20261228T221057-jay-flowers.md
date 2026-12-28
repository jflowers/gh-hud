---
tag: dispatch-review-replies
author: jay-flowers
category: pattern
created_at: 2026-12-28T22:10:57Z
identity: dispatch-review-replies-20261228T221057-jay-flowers
tier: draft
as_of: "gh-hud@c3d3101a98535d5906da8424daf67286b394feee"
evidence:
  - "dispatch:b405a47f-1704-4964-8966-4f27b2296e91"
---

Review-reply stamp re-draft avoidance: use HeadOID plus sorted threadID:lastCommentID waiting component with more| prefix and empty-component-unknown fail-closed (40-hex head, delimiter validation) rather than UpdatedAt, so labels/CI/reactions never lapse a draft. Test gate: fakeSupervisor filed channel sent under Dispatcher.mu with reviewFiled hook, so the receive orders the store read after the filing without sleeps.
