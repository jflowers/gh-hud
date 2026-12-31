---
tag: dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-31T18:51:40Z
identity: dispatch-20261231T185140-jay-flowers
tier: draft
as_of: "gh-hud@5ccab8b5acd52c70ca7671315019d8f6f379fc49"
---

A verdict cache keyed by identity (machine, binary path, self-reported version string) cannot deliver a content guarantee: the checksum verification must run ahead of the cache lookup, or a same-key swap inherits the cached verdict. In gh-hud PR #1135, ensureV2Confinement checks the machine|binary|version-keyed cache before any pin verification — verifyV2Binary lives only in the cache-miss probe path (v2ProbeRoot) — so a same-path binary swap that still reports the same version launches unverified for up to the 5-minute TTL, while README/CHANGELOG claim "the pin check and the probe run again" for any same-path swap. Either scope the doc claim to version-changing swaps (the launch gates probe the version fresh, so those do miss the cache) or hoist the content check above the cache lookup.
