---
tag: mac-app
author: jay-flowers
category: pattern
created_at: 2026-12-20T19:29:49Z
identity: mac-app-20261220T192949-jay-flowers
tier: draft
as_of: "gh-hud@737057e6028fb11cd20558799b5b34fdd94f601d"
---

gh-hud's macOS alert plumbing is pinned per alert type in macos/Sources/GHHudChecks/main.swift via Links.alertTitle/Links.paneForAlert checks (e.g. the reindex-failed block around line 1066). Every new AlertType must extend that block — and android NoticesTest.alertTitlesAndLinks for the Android title mapping — or the new alert's desktop title and pane routing ship unguarded.
