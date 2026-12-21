---
tag: process-management
author: jay-flowers
category: gotcha
created_at: 2026-12-21T13:02:56Z
identity: process-management-20261221T130256-jay-flowers
tier: draft
as_of: "gh-hud@061025f7f37dcddeae45f2d30f4ccaefd8752b17"
---

After a hard restart (not an exec-style in-place restart), reaping a persisted child by bare PID liveness (kill(pid,0)) breaks on PID recycling: once init reaps the orphan, any process that lands on the recorded PID keeps the run record unfinished forever, and any automatic past-deadline kill logic then sends SIGTERM to an unrelated process group on every pass. Zombies hold their PID, so the exposure exists only in the reparented-after-crash path — verify process identity (start time or name) before trusting a stored PID, or bound the automatic kill window.
