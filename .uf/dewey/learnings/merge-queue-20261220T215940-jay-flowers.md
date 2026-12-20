---
tag: merge-queue
author: jay-flowers
category: gotcha
created_at: 2026-12-20T21:59:40Z
identity: merge-queue-20261220T215940-jay-flowers
tier: draft
as_of: "gh-hud@bb19dea37062a97eaa6ed9e11109ed7df71985dc"
---

In gh-hud, any action that lands commits on a PR's head branch is a push for every purpose GitHub enforces: merging a stacked child into its parent dequeues a parent sitting in a merge queue, exactly as a rebase or fix push would. The codebase's own discipline (coord.go: no step starts on a queued PR, since a push would take it out) must extend to indirect mutations — a stack-detection index keyed only by branch names (stackedOn) hides the parent's queue/hold/draft state from the child's merge decision, so the gate needs the parent item, not just its branch name.
