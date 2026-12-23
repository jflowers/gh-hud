---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-23T19:06:08Z
identity: test-quality-20261223T190608-jay-flowers
tier: draft
as_of: "gh-hud@65a88cf02d5f8bb66d84a931c1874410ab3b08fc"
---

A harness whose default fake errors on an optional dependency silently narrows what golden-string tests can reach. gh-hud's fleet fakeGH ships a nil compare map, so the rolling-range read always fails and the rollout-done notice's "(N commits)" suffix never appears in done_test.go's golden strings; the branch only executes in summary tests that never assert its output. Execution without assertion is not coverage: when documentation promises a contract element, the feature's own test file needs a fixture that produces it (seed pinOnlyRange plus a compare entry with commits), or the branch is regression-unprotected.
