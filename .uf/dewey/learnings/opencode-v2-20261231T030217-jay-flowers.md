---
tag: opencode-v2
author: jay-flowers
category: gotcha
created_at: 2026-12-31T03:02:17Z
identity: opencode-v2-20261231T030217-jay-flowers
tier: draft
as_of: "gh-hud@7f0e7177e40e91f8ad3e0e221ddd789808483414"
evidence:
  - ".uf/artifacts/dispatch/b5dbf109-f88d-4019-a067-974698795ee9.json"
  - "internal/dispatch/ocversion.go"
  - "internal/dispatch/dispatch.go"
---

In gh-hud's internal/dispatch, launch-time version decisions must not read a cache validated for a different contract. The session-read TTL cache (ocversion.go versionAtUse, 5-minute TTL, keyed machine|user) was designed for parse-shape selection, where a wrong guess fails closed at decode time. herdrLaunchMajor gated the v2 confinement gate, the pin check, and the subagent gate on that cache (d.majorFor): a v1→v2 opencode upgrade on a running hub left a ≤5-minute window where every herdr dispatch served the stale major 1, built the v1 pane line (OPENCODE_PERMISSION, no config payload, no confinement probe), and skipped the v2 gates entirely — while v2 default-allows external paths, so the run was unconfined. localLaunchMajor in the same file probes fresh per dispatch (~100ms subprocess, 5s bound), which is the discipline launch gates need: a fresh probe at launch, or a cache whose invalidation is tied to the binary's identity (path/mtime), not to a TTL. Cached answers are for reads that fail closed on a wrong shape; launch decisions fail open on a stale one.
