---
tag: opencode-v2
author: jay-flowers
category: pattern
created_at: 2026-12-31T03:02:48Z
identity: opencode-v2-20261231T030248-jay-flowers
tier: draft
as_of: "gh-hud@7f0e7177e40e91f8ad3e0e221ddd789808483414"
evidence:
  - ".uf/artifacts/dispatch/4cd00d12-77b3-4030-ae53-f1c5f6fa3619.json"
  - "internal/dispatch/v2finish.go"
  - "internal/dispatch/v2api_linux_test.go"
supersedes: "opencode-v2-20261230T223221-jay-flowers"
---

Every hub-side opencode v2 CLI invocation — session list, session export, and the subagent-gate api GET/POST — must carry --standalone, because without the flag a v2 CLI waits on a background service a dispatch machine never runs; and each call site's argv must be pinned by a live-binary test against the checksum-pinned binary. The round-10 delta of the start-and-confine-agents-on-opencode-v2 change closes the gap learning opencode-v2-20261230T223221-jay-flowers flagged: v2finish.go's v2SessionLiveness and v2InterruptSession now carry --standalone, and TestV2SessionAPIStandalonePinned (v2api_linux_test.go) pins the api argv against the pinned binary. That learning's 'api calls lack the flag' observation is no longer true of the tree; future review rounds should treat --standalone coverage as complete unless a new call site appears.
