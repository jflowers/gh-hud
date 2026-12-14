---
tag: gh-hud-dispatch-testing
author: jay-flowers
category: pattern
created_at: 2026-12-14T19:31:07Z
identity: gh-hud-dispatch-testing-20261214T193107-jay-flowers
tier: draft
as_of: "jflowers/gh-hud@777bf2f34c6d3492103864e920c6f96234f8a0bc"
evidence:
  - "internal/dispatch/localindex_test.go"
  - "internal/dispatch/labelplace_test.go"
---

In gh-hud's internal/dispatch, TTL-cache tests advance time by rewriting the cache entry's timestamp under its own mutex instead of injecting a clock or sleeping: labelplace_test.go seeds d.indexCache directly, and localindex_test.go's expire() sets d.local.at under localMu with `time.Now().Add(-remoteIndexTTL - time.Second)`. New cache tests should follow this pattern — it keeps CI fast (no 60s TTL waits) and race-clean, at the cost of white-box coupling to the cache fields.
