---
tag: state-management
author: jay-flowers
category: gotcha
created_at: 2026-12-29T15:38:17Z
identity: state-management-20261229T153817-jay-flowers
tier: draft
as_of: "gh-hud@824c7974c8ce04f1e40f72703fafd30b805520e8"
evidence:
  - ".uf/artifacts/dispatch/5f183a43-f93a-477c-a2cf-c45a1b20f7f9.json"
  - "internal/dispatch/epics.go:284"
---

In gh-hud, a wait or escalation sourced from an in-memory snapshot that fills asynchronously (the releases watcher reads its manifest only when Run starts) must distinguish "not covered" from "not read yet". Mapping snapshot-absence straight to "the watcher isn't watching it" makes every hub restart transiently un-finish an outcome-held epic — Complete and Summary cleared, the finish note re-fired, a false remediation line posted to the progress comment, and stall-case facts re-stamped — because the epic status pass can beat the watcher's first read. An absent answer from a snapshot with no read marker is three-valued (covered, not covered, unread); the consumer that names a reason must either pick the branch that names the true one or hold the previous wait state until the first read lands. Extends the never-mistake-unknown-for-done discipline from the value of a read to the fact of a read.
