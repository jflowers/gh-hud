---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-18T15:57:49Z
identity: test-quality-20261218T155749-jay-flowers
tier: draft
as_of: "gh-hud@ce8143775e72f2b0d07d9b9d617395ac170d0662"
---

A context.WithTimeout wrap around a call whose test double ignores ctx is dead test surface: the deadline can never fire in tests, so removing the wrap leaves the suite green and the hang it guards can silently regress (gh-hud PR #492: fleet.doDrain's probeTimeout wrap around Scheduler.LiveOn was untestable because fakeScheduler.LiveOn returned instantly while fakeRunner had a statusHang mode). Every timeout added at a seam needs two companions: (1) a hang mode on the fake — block on <-ctx.Done() and return a failure-shaped result — and (2) a watchdog-shaped test that runs the entry point on a goroutine, t.Fatal's through select/time.After when it never returns, then asserts the post-timeout state (machine stays draining, later machines stay pending). That makes TC-006's "fails without the fix" criterion mechanically checkable: without the wrap the fake blocks on a never-canceled parent ctx and the watchdog fires.
