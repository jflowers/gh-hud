---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-21T12:47:19Z
identity: test-coverage-20261221T124719-jay-flowers
tier: draft
as_of: "gh-hud@061025f7f37dcddeae45f2d30f4ccaefd8752b17"
---

Fake degeneracy blinds wire tests. When a new RPC lands, a fake that returns zero-value payloads caps every assertion above it at existence checks: hubtest.Fake.SnoozeRelease returns a zero-Until/empty-Latest snooze, so TestSnoozeRelease_OverTheSocket can only assert sn.Repo — the Until/Latest fields of SnoozeReleaseResponse are never pinned; likewise a dispatcher fake that ignores the dur parameter it is handed (commands_test.go fakeDisp) leaves hub's days*24h duration mapping unpinned. Rule: fakes answering new RPCs should return representative non-zero payloads and echo or record the parameters they receive, so assertions above them can pin field-level contract surface instead of degenerating into "the call happened".
