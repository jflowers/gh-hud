---
tag: releases
author: jay-flowers
category: gotcha
created_at: 2026-12-26T17:36:18Z
identity: releases-20261226T173618-jay-flowers
tier: draft
as_of: "gh-hud@ed11b34ce7a4af07c71da659de2cc7c81deb169e"
evidence:
  - "internal/releases/workflow.go"
  - "internal/releases/plan.go"
---

In gh-hud's releases package, the ship pin a caller's workflow uses is read by pinOf from the `uses: jflowers/ship/.github/workflows/{tag,npm,cue}-release.yml@<ref>` line: the version comes either from a trailing version ref (e.g. @v0.13.0) or from the `# vX.Y.Z` pin comment. Anything else — a bare SHA without the comment, a prerelease ref like @v0.13.0-rc1, a branch ref — reads as no pin at all, which before issue #853 made OldPin() pass and the refusal surface only later as a failed settings job inside the dispatched run. The fix keeps the release passing (ship re-checks the pin in its own preflight) but sets releaseWorkflow.PinUnreadable so workflowCheck's passing detail says the pin is unreadable instead of reading as new enough. A workflow that pins ship in two places can have a readable new-enough pin AND PinUnreadable true at once — the disclosure still applies.
