---
tag: test-quality
author: jay-flowers
category: gotcha
created_at: 2026-12-20T21:50:18Z
identity: test-quality-20261220T215018-jay-flowers
tier: draft
as_of: "gh-hud@bb19dea37062a97eaa6ed9e11109ed7df71985dc"
---

In gh-hud test fakes, an injected failure arm nobody exercises is the tell for a missing error-path test. PR #577's wrapGitHub.post fails only on the second POST to a path (g.failOn == path && len(g.posts) > 1), a capability built to hit WrapUpRelease's opened-piece-but-epic-open-failed path — which orphans an open human-gate issue on GitHub and whose error must name that piece ref for manual cleanup — yet no test ever set failOn to the issues path; only the addSubIssue failure was exercised. When a fake grows a conditional failure capability, grep its test file for a use of that arm before declaring the flow's error paths covered: an unused arm usually marks the error contract (here, the orphaned ref to fix by hand) that no assertion pins.
