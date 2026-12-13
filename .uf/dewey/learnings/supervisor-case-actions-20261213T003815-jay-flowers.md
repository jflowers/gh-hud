---
tag: supervisor-case-actions
author: jay-flowers
category: pattern
created_at: 2026-12-13T00:38:15Z
identity: supervisor-case-actions-20261213T003815-jay-flowers
tier: draft
as_of: "gh-hud@c9a8327f846124ca7557c2182c01921687eb70aa"
---

In the supervisor-case-actions feature, the first-tap-wins idempotency guard for ExecuteCaseAction must be held as a critical section across the FR-015 liveness re-check and the immediate-tier side effect. The initial implementation held the lock only for the existence check, allowing a concurrent tap to slip through between liveness validation and GitHub dispatch. The correct pattern is to claim the execBusy map entry under execMu before any validation, keep it held through re-validation and dispatch, and release only after writing the audit entry — this prevents double-execution while still allowing concurrent taps on different case:action pairs.
