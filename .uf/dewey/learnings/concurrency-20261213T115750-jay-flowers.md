---
tag: concurrency
author: jay-flowers
category: gotcha
created_at: 2026-12-13T11:57:50Z
identity: concurrency-20261213T115750-jay-flowers
tier: draft
as_of: "jflowers/gh-hud@c9a8327f846124ca7557c2182c01921687eb70aa"
evidence:
  - ".uf/artifacts/dispatch/fbfca023-bd01-4034-b6ec-9b4caa3f1f61.json"
  - "dewey:internal/dispatch/supervisor_execute.go"
---

In gh-hud's undo-window machinery (internal/dispatch/supervisor_execute.go), commitPending holds the hub-wide pendingMu across the deferred side effect (GitHub push / agent dispatch bounded by a 2-minute timeout). The comment justifies it as preventing supersession between check and push, but pendingMu does not serialize the case-refresh path, so it buys no correctness — while blocking CancelPendingAction, openPending, and sibling expiries hub-wide. When reviewing lock-scoped side effects, verify the lock actually covers the state whose mutation it claims to prevent, and prefer narrowing the critical section to the state read/modify/transition, running network I/O outside it. Commit-time drift is better handled by a re-validation inside the backend (execNoopPush already does this).
