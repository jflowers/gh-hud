---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-20T19:47:00Z
identity: test-coverage-20261220T194700-jay-flowers
tier: draft
as_of: "gh-hud@a71558f62132405c5b2becf84215e0741b81b61e"
---

In gh-hud, a matcher that returns the first matching candidate needs a fixture where a filter-violating candidate is the ONLY one present — a distractor placed after the target in iteration order does not exercise the filter at all, because first-match-by-order returns the target even with the filter deleted. PR #553's TestCut_Dispatches put an old run (same head_sha, created before the since watermark) behind the new run in the dispatch-runs response, so both of findRun's filters (head_sha match, created_at >= since) could be removed with the suite green, and a regression could hand the user an unrelated dispatch run's URL after an approved release. Tell: mentally delete each filter in the matcher and ask whether any fixture's assertion would then fail; if not, add the negative case where the only candidate violates one filter and the matcher must return the empty result. Extends learning/test-coverage-20261216T222119's arm-level asymmetry rule from record assertions to selection filters.
