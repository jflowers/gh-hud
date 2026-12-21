---
tag: process-management
author: jay-flowers
category: gotcha
created_at: 2026-12-21T13:02:55Z
identity: process-management-20261221T130255-jay-flowers
tier: draft
as_of: "gh-hud@061025f7f37dcddeae45f2d30f4ccaefd8752b17"
---

A hard duration cap enforced only with SIGTERM is unenforceable when the detached wrapper traps TERM and waits for its child: the wrapper outlives the signal by design, so the cap depends entirely on the agent honoring TERM. A wedged agent then holds its slot and checkout forever while the supervisor re-sends SIGTERM every pass. The enforceable pattern is TERM, then a bounded grace period, then SIGKILL — gh-hud's own dewey reindex script (SIGTERM, 10s, SIGKILL against the recorded process group) already models this for detached runs.
