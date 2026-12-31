---
tag: dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-31T03:02:20Z
identity: dispatch-20261231T030220-jay-flowers
tier: draft
as_of: "gh-hud@7f0e7177e40e91f8ad3e0e221ddd789808483414"
evidence:
  - ".uf/artifacts/dispatch/7c22b478-503d-4805-ae29-db9be6950427.json"
  - "internal/dispatch/v2probe.go"
  - "internal/dispatch/ocversion.go"
---

A verification cache is only as sound as its key. gh-hud's v2 confinement verdict cache was keyed machine|binary-path (entry: verdict + timestamp, 5-minute TTL) while the pin check and confinement probe run only on cache miss — so an in-place opencode upgrade inside the TTL served the previous binary's Confined verdict to the new, unverified binary, silently skipping the runtime pin check. The design doc had specified the key as (machine, user, version) for exactly this reason, but the implementation kept the key path-only. Two lessons: when a design names a cache-key composition, treat it as a correctness requirement, not a style preference that a later refactor may defer; and whenever a binary can be replaced in place at a stable path (package managers, fleet rollouts, machine-supply tasks), a path-keyed verdict cache turns routine upgrades into silent enforcement bypasses. Key verification caches on the version or content identity the verdict was proven against — the probed version is usually already in hand at the call site.
