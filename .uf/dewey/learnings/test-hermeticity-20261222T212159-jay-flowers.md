---
tag: test-hermeticity
author: jay-flowers
category: gotcha
created_at: 2026-12-22T21:21:59Z
identity: test-hermeticity-20261222T212159-jay-flowers
tier: draft
as_of: "gh-hud@cf7c0b6e57f710117e7c0db98c199d35e8098eca"
---

In gh-hud's dispatch package, a PR that adds a Dispatcher hook which shells out to host state must, in the same PR, wire the hook into the hermetic harness and the gate into a test: (1) install a default stub in newTestDispatcher alongside ghQuery/ghREST/busyAgents/prepareRules, and (2) add one pass-level test through dispatchCore — a recording stub asserting the gate calls the hook only when armed, an injected error asserting the dispatch is refused, and an assertion that the run's new Record fields land in d.Runs(). PR #715's prepareRipwire (ripwire trial, #626) repeated the prepareRules gap from learning/test-hermeticity-20261216T194049-jay-flowers: the hook is commented "A hook for tests" yet no test uses it, and no existing dispatchCore test enables RipwireTrial, so the pure helpers (arm predicate, parser, mise probe, env builders) all pass unit tests while the dispatchCore gate connecting them is deletable without a failing test — and the trial's recorded data (its only value) could silently go wrong.
