---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-16T23:43:32Z
identity: test-coverage-20261216T234332-jay-flowers
tier: draft
as_of: "gh-hud@f85776abd30f561a0724eb5a36265438722ed8a9"
---

In gh-hud's dispatcher, a new branch that clones a tested sibling — stallOf's gate fixRunStall arm (recover.go) mirroring the rule arm, both added by one PR — still needs its own matrix row driven through the same entry point (AutoDispatch, via gateDispatcher + addGate + a seeded failed fix run). "The twin is tested" is not coverage: the gate arm's regressions (inverted retry flag, dropped Due: from, fixPostsWaiting's gate leg never reading the gate's fix post) keep the suite green because every gate test either seeds no fix run (old timer path) or seeds fixRunsSeen directly (live stage only). Extension of learning/test-coverage-20261215T193227's branch-per-row rule to symmetric clones.
