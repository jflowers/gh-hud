---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-18T15:41:41Z
identity: test-coverage-20261218T154141-jay-flowers
tier: draft
as_of: "gh-hud@b9f9929bb57fddcbfa6e02ca1fd79bce77d8e5fe"
---

In gh-hud, a fix that puts a deadline on a rollout-goroutine call needs a hang-mode fake for every call site that got one, not just the incident's own. PR #492 (fleet probe timeout) added fakeRunner.statusHang (block on <-ctx.Done(), return a discarded error) so the hung --status probe got a regression test that fails without the fix — but fakeScheduler.LiveOn ignores its ctx and returns instantly, so doDrain's new context.WithTimeout wrap is deletable with the whole suite green, and a hung LiveOn in production re-wedges the rollout exactly like the 14h45m incident the PR fixes. Tell: when a production call site gains a deadline-bearing ctx, grep its fake for ctx use; a fake that never reads ctx cannot express the hang the deadline guards. Mirror the hang mode into every such fake and add the watchdog test shape (run poll on a goroutine, t.Fatal via select/time.After if it never returns).
