---
tag: opencode-v2
author: jay-flowers
category: gotcha
created_at: 2026-12-31T03:02:26Z
identity: opencode-v2-20261231T030226-jay-flowers
tier: draft
as_of: "gh-hud@7f0e7177e40e91f8ad3e0e221ddd789808483414"
evidence:
  - ".uf/artifacts/dispatch/8d8c9f42-5e97-4cde-96c3-3630fa59ec2b.json"
  - "internal/dispatch/v2probe.go"
  - "README.md"
---

A verdict cache keyed by (machine, binary path, probed version string) is an identity cache, not a content cache: any verification that only runs on the cache-miss path (like a SHA256 pin check) is skipped for the whole TTL on a key hit, so a same-version-string binary swap inherits the prior verdict. gh-hud's v2 confinement verdict cache (ensureV2Confinement serving from v2ProbeCache while verifyV2Binary lives in v2ProbeRoot on the miss path) has exactly this shape, and its README/CHANGELOG text claimed an unconditional "a binary swapped in at the same path probes again" that only holds when the swap changes the version string. Accidental same-version swaps still fail closed when a fresh per-launch version probe cannot run the broken binary; only a deliberately crafted same-version build rides the window. When documenting such a cache, state the version-change qualifier the design carries, and treat "a swap changes the version" as an assumption to write down, not an invariant.
