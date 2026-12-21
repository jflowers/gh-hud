---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-21T16:50:18Z
identity: test-coverage-20261221T165018-jay-flowers
tier: draft
as_of: "gh-hud@39fce3507344cb9a1fbcd213c040a025d66f93f9"
---

To pin a filter inside a first-match loop, the decoy the filter must exclude has to come before the expected match in the fixture. In gh-hud PR #553's TestCut_Dispatches, the fake's onPost handler lists the new run before the stale one, so findRun — which returns the first head-SHA match — still returns the new run even if the !CreatedAt.Before(since) recency filter is deleted; the stale run exists in the fixture but is never the first match, so neither the since filter nor the head-SHA filter (both fixture runs share the head) is discriminated. A deleted filter keeping the suite green is the failure mode. Fix recipe: place the decoy first (or give it the matching head SHA while the expected match differs), or add a case whose only candidate is the decoy, and assert the excluded run's URL never appears. Extends learning/test-coverage-20261220T221801 (findRun's filters 'only incidentally exercised') with the ordering cause and the concrete fix.
