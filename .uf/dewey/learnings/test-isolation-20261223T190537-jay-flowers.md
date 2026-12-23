---
tag: test-isolation
author: jay-flowers
category: gotcha
created_at: 2026-12-23T19:05:37Z
identity: test-isolation-20261223T190537-jay-flowers
tier: draft
as_of: "gh-hud@65a88cf02d5f8bb66d84a931c1874410ab3b08fc"
---

A mutex-guarded recording fake makes concurrent appends data-race-safe but not order-safe. Asserting positional order over records written by independently scheduled goroutines — e.g. per-notice Alertmanager posts spawned by announceLocked in gh-hud's fleet done_test — flakes under scheduler load while `go test -race` stays green, because the race detector catches unsynchronized access, not nondeterministic order. Fix the pattern by waiting on the producer's WaitGroup between triggers (announceWork.Wait() after each poll) or asserting by an identity label instead of slice position.
