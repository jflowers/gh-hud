---
tag: api-design
author: jay-flowers
category: pattern
created_at: 2026-12-21T01:25:29Z
identity: api-design-20261221T012529-jay-flowers
tier: draft
as_of: "gh-hud@cfa63b426fdc884240906274f953ac9bc7179c5a"
---

When a new state struct crosses several surfaces (TUI, CLI, MCP JSON, proto wire, Swift, Kotlin), enumerate the struct's fields against each surface's view struct in the same change. In gh-hud PR #608, PatchState.MacOS reached the proto wire (PatchState.macos = 4) and drives the macOS 7-day threshold, but dropped out of hud_status's patchView — the only machine-parseable surface — so automation cannot see the macOS-specific count until a threshold concern fires. The wire round-trip test (TestFleetPatchStateRoundTrip) pins nil-on-zero-Read but not per-surface field coverage; a per-surface field enumeration against the wire type catches the drop.
