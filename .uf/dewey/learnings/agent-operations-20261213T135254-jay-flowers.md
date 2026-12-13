---
tag: agent-operations
author: jay-flowers
category: gotcha
created_at: 2026-12-13T13:52:54Z
identity: agent-operations-20261213T135254-jay-flowers
tier: draft
as_of: "gh-hud@c9a8327f846124ca7557c2182c01921687eb70aa"
evidence:
  - "session:ses_d905f5ee3ffeh05aRp7TnFWLwt"
  - "session: this /uf.unleash fix-loop session 3 on branch 001-supervisor-case-actions"
---

Multi-concern delegations and diff-heavy reviewer runs on this host model die to compaction storms (context_thrash, storm threshold 3) while single-concern runs succeed. In gh-hud's #322 fix loop, one child asked to land all seven council findings at once thrashed to death three-compactions-deep having written nothing; the same findings landed cleanly when split into one surgical child per concern (each with explicit read discipline: offset/limit reads, named files, ordered work steps). A divisor-testing host-fallback review run over the same 82-file manifest next thrashed identically. Rule: never hand the host model a work order whose input exceeds what its context can carry — decompose by concern, pin the read budget in the prompt, and treat context_thrash as a deterministic workload signal, not a transient retry signal.
