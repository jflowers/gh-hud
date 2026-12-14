---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-14T19:31:10Z
identity: test-quality-20261214T193110-jay-flowers
tier: draft
as_of: "jflowers/gh-hud@777bf2f34c6d3492103864e920c6f96234f8a0bc"
evidence:
  - "internal/dispatch/localindex.go"
  - "internal/dispatch/localindex_test.go"
---

A branch that current production wiring cannot reach still needs a pinning test when it guards an exported contract: Options.Rediscover is exported API, and localIndex()'s `err == nil && ix != nil` guard documents "a failed or empty rescan keeps the last good index" — but only the error half is tested. Reachability is not contract; the nil-return half can regress (guard simplified to `err == nil`) while every wiring-reachable test still passes, silently disabling auto-dispatch via the nil index.
