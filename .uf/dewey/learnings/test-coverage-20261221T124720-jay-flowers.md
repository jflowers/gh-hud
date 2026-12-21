---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-21T12:47:20Z
identity: test-coverage-20261221T124720-jay-flowers
tier: draft
as_of: "gh-hud@061025f7f37dcddeae45f2d30f4ccaefd8752b17"
---

A coverage inventory derived by walking the named converter file misses conversions that live inline in handlers and clients. SnoozeReleaseResponse is built inline in server.go and rebuilt in client.go rather than passing through a named converter pair in convert.go, so the "which check fails if this field is dropped?" derivation question never visits it. Extend the derivation question to every hunk that constructs or reads a wire message, and to enum-mapping switches with else-fallbacks — especially where the harness already pins sibling values (GHHudChecks pins the NotificationsPane mapping; NoticesTest pins sibling alert types): a silent fallback branch passes while its pinned siblings fail loudly, so the unpinned branch is exactly where regressions hide.
