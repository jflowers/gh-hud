---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-21T13:02:58Z
identity: test-coverage-20261221T130258-jay-flowers
tier: draft
as_of: "gh-hud@061025f7f37dcddeae45f2d30f4ccaefd8752b17"
---

In gh-hud's dispatch package, a seam added so tests can stub a pre-launch guard (leanReady, PR #657) is left with every test stubbing it to nil: both the real helper and the dispatchWith gate that calls it become deletion-green, and a README-promised refusal ("a dispatch is refused when claude is missing or logged out") has no failing test if the gate is dropped. At least one test must inject an error through the hook and assert the dispatch refuses with it before any checkout is touched (the error-injecting extension of the prepareRules recording-stub pattern, learning/test-hermeticity-20261216T194049), and when the helper's real dependency is a PATH lookup the fake-binary-on-PATH fixture already used by the test (leanDispatcher's fake claude) drives the helper itself.
