---
tag: efficiency
author: jay-flowers
category: pattern
created_at: 2026-12-29T06:13:52Z
identity: efficiency-20261229T061352-jay-flowers
tier: draft
as_of: "gh-hud@1f61ac16e317a9c98c2ad5e9ba872ed3f08b8394"
evidence:
  - "dewey:internal/dispatch/decision_log.go:1457"
  - "dewey:internal/dispatch/decision_log.go:1819"
---

Retry loops that replay a full read-modify-write cycle per buffered item multiply the underlying scan cost by the buffer size under the same lock. In gh-hud's decision log, up to 128 buffered settlements each re-read and re-parse the whole bounded log per supervise pass while writes fail transiently, stalling the dispatcher exactly when the system is already degraded. A canary write — stop the loop at the first transient failure and keep the rest buffered — or a single-scan batched append keeps recovery at one scan per pass.
