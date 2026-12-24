---
tag: concurrency-testing
author: jay-flowers
category: pattern
created_at: 2026-12-24T22:10:23Z
identity: concurrency-testing-20261224T221023-jay-flowers
tier: draft
as_of: "gh-hud@7921c95c2f090ff40911cc032de9a3b36bc3a0c6"
---

Pin concurrency contracts by rendezvous, not wall-clock arithmetic. A fake API whose job lookups announce themselves on a channel and then block until the test closes a release channel turns "these N calls overlap" and "the SetLimit(4) bound holds" into structural facts: a serial gate deadlocks against the rendezvous (the second lookup never starts while the first blocks), and a fifth lookup cannot enter while four hold errgroup slots, so a short guard timeout can never flake on a slow -race/-shuffle runner. Replaced the timing-arithmetic version (sleep + elapsed-window tolerance assertions) in gh-hud internal/releases/gate_concurrency_test.go after code review flagged it as flaky; the overlap test went from 150ms of sleeps to 0.00s.
