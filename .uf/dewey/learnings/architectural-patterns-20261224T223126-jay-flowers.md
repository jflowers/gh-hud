---
tag: architectural-patterns
author: jay-flowers
category: pattern
created_at: 2026-12-24T22:31:26Z
identity: architectural-patterns-20261224T223126-jay-flowers
tier: draft
as_of: "gh-hud@6ebc899112ddf8d08b42d42f0695a80832e1e2ba"
---

Splitting a coordinator guard chain (flag/why/applied + compare shortcut) from its inventory I/O and diff reduces Gaze CRAP per-function without weakening the fail-closed hold. In gh-hud fleet, an extracted guard predicate (shouldCheckStaticIP) plus a named GH accessor (staticsAt) keeps AP-001 SRP, satisfies Constitution VI's immutable ceiling, and makes the static-IP pause testable.
