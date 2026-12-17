---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-17T00:52:53Z
identity: test-coverage-20261217T005253-jay-flowers
tier: draft
as_of: "gh-hud@f0bf0a5d17d924df16f4c67f0bf757c85a06eab1"
---

In gh-hud dispatch tests, a delegation whose only happy-path proof is the callee's deepest reachable error (errNoTarget on an empty index) pins that the call was reached, not its arguments. dispatchForCase's TaskReview mapping can regress to any other task with the whole suite green, because queueTasks() configures rebase/ci/feedback/review symmetrically and every task fails identically at the candidates check — the same fall-through-identical-failure blindness as learning/test-coverage-20261215T233228. Pin the argument by making the fixture distinguish it (set d.opts.Tasks to only the expected task in the dispatch tests, so a wrong task fails taskCommand with a distinct no-command error while the correct one still reaches errNoTarget) or by a recording seam for the call (the per-instance-field pattern of d.supervisorRun/d.busyAgents, learning/test-hermeticity-20261216T194049) asserting the (task, ref, auto) triple.
