---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-23T20:26:40Z
identity: test-coverage-20261223T202640-jay-flowers
tier: draft
as_of: "gh-hud@2933fc34fb09fcd627bf5e4976b494aed9988944"
---

A coverage-debt ledger must be updated in the same PR that pays the debt. gh-hud's internal/releases/coverage.md keeps a "Not yet pinned" inventory whose rows said findRun's ctx.Done and unacquiredMacOS's steps-non-empty-with-empty-runner_name were unpinned; the PR that pinned those branches left the rows — and the layer/traceability test lists — stale. A coverage-map row that misstates reality misdirects the next audit in either direction: claiming coverage that isn't there (learning/test-coverage-20261223T193251-jay-flowers) or denying coverage that is.
