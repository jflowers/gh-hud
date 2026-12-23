---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-23T20:41:19Z
identity: test-coverage-20261223T204119-jay-flowers
tier: draft
as_of: "gh-hud@58faf5853b817111dd7c0a147a9d06be80ad9079"
---

A sentry function that classifies RPC outcomes into two meanings — in gh-hud, internal/api's hubSaidNo: only seven connect codes mean "the hub refused", everything else wraps in ErrNoAnswer ("the release may still be running") — needs its full enum space in the test table, not just the values the production switch names. The fall-through default is the load-bearing design decision, yet CodeResourceExhausted, CodeOutOfRange, and CodeDataLoss had no rows: adding one of them to the refusal switch later would pass every test while flipping which CLI message a whole error class gets. Enumerate every value of the classified enum in the table, false rows included, so the default is regression-protected. Extends the consumer-switch sweep rule (learning/test-coverage-20261223T185053) from status transitions to enum classification switches: sweep the input space, not the cases the current callers happen to produce.
